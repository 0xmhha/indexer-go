package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// KeyValueStore is the storage port of the notification service: plain
// key-value access to the indexer's database.
type KeyValueStore interface {
	Put(ctx context.Context, key, value []byte) error
	Get(ctx context.Context, key []byte) ([]byte, error)
	Delete(ctx context.Context, key []byte) error
	Iterate(ctx context.Context, prefix []byte, fn func(key, value []byte) bool) error
}

var _ Storage = (*PebbleStorage)(nil)

// unsyncedPutter is a store that can write without waiting for the disk
// (storage.PebbleStorage.PutUnsynced).
type unsyncedPutter interface {
	PutUnsynced(ctx context.Context, key, value []byte) error
}

// put writes a key without waiting for the disk when the store can: a
// notification lost in a system crash is created again (its event is
// delivered again: the outbox cursor and the block it follows are written
// after it, and the first synced write makes all of them durable) or, for
// a delivery status, delivered again. Waiting for an fsync per key held
// fast notifications back by seconds (subscriptions design phase 6).
func (s *PebbleStorage) put(ctx context.Context, key, value []byte) error {
	if u, ok := s.store.(unsyncedPutter); ok {
		return u.PutUnsynced(ctx, key, value)
	}
	return s.store.Put(ctx, key, value)
}

// removeOld deletes an expired record without waiting for the disk when the
// store can: the next cleanup repeats a delete that a system crash lost.
func (s *PebbleStorage) removeOld(ctx context.Context, key []byte) error {
	if u, ok := s.store.(interface {
		DeleteUnsynced(ctx context.Context, key []byte) error
	}); ok {
		return u.DeleteUnsynced(ctx, key)
	}
	return s.store.Delete(ctx, key)
}

// get reads a key, nil if it is absent: the indexer's store reports an
// absent key as port.ErrNotFound.
func (s *PebbleStorage) get(ctx context.Context, key []byte) ([]byte, error) {
	data, err := s.store.Get(ctx, key)
	if errors.Is(err, port.ErrNotFound) {
		return nil, nil
	}
	return data, err
}

// PebbleStorage implements the Storage interface over a KeyValueStore (the
// indexer's Pebble database).
type PebbleStorage struct {
	store KeyValueStore
}

// NewPebbleStorage creates a new PebbleStorage.
func NewPebbleStorage(store KeyValueStore) *PebbleStorage {
	return &PebbleStorage{store: store}
}

// SaveSetting saves a notification setting.
func (s *PebbleStorage) SaveSetting(ctx context.Context, setting *NotificationSetting) error {
	data, err := json.Marshal(setting)
	if err != nil {
		return fmt.Errorf("failed to marshal setting: %w", err)
	}

	key := NotificationSettingKey(setting.ID)
	return s.put(ctx, key, data)
}

// GetSetting returns a notification setting by ID.
func (s *PebbleStorage) GetSetting(ctx context.Context, id string) (*NotificationSetting, error) {
	key := NotificationSettingKey(id)
	data, err := s.get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get setting: %w", err)
	}
	if data == nil {
		return nil, nil
	}

	var setting NotificationSetting
	if err := json.Unmarshal(data, &setting); err != nil {
		return nil, fmt.Errorf("failed to unmarshal setting: %w", err)
	}

	return &setting, nil
}

// DeleteSetting deletes a notification setting.
func (s *PebbleStorage) DeleteSetting(ctx context.Context, id string) error {
	key := NotificationSettingKey(id)
	return s.store.Delete(ctx, key)
}

// ListSettings returns notification settings matching the filter.
func (s *PebbleStorage) ListSettings(ctx context.Context, filter *SettingsFilter) ([]*NotificationSetting, error) {
	prefix := NotificationSettingKeyPrefix()

	var settings []*NotificationSetting
	count := 0
	offset := 0
	if filter != nil {
		offset = filter.Offset
	}
	limit := 100
	if filter != nil && filter.Limit > 0 {
		limit = filter.Limit
	}

	err := s.store.Iterate(ctx, prefix, func(key, value []byte) bool {
		// Check limit
		if len(settings) >= limit {
			return false
		}

		var setting NotificationSetting
		if err := json.Unmarshal(value, &setting); err != nil {
			return true // Skip invalid entries
		}

		// Apply filters
		if filter != nil {
			if filter.Enabled != nil && setting.Enabled != *filter.Enabled {
				return true
			}
			if len(filter.Types) > 0 {
				found := false
				for _, t := range filter.Types {
					if setting.hasChannel(t) {
						found = true
						break
					}
				}
				if !found {
					return true
				}
			}
		}

		// The offset counts the settings the filter keeps.
		if count < offset {
			count++
			return true
		}

		settings = append(settings, &setting)
		return true
	})

	if err != nil {
		return nil, fmt.Errorf("failed to list settings: %w", err)
	}

	return settings, nil
}

// SaveNotification saves a notification.
func (s *PebbleStorage) SaveNotification(ctx context.Context, notification *Notification) error {
	data, err := json.Marshal(notification)
	if err != nil {
		return fmt.Errorf("failed to marshal notification: %w", err)
	}

	// Create status index
	statusKey := NotificationStatusIndexKey(
		string(notification.Status),
		notification.CreatedAt.UnixNano(),
		notification.ID,
	)
	if err := s.put(ctx, statusKey, []byte(notification.ID)); err != nil {
		return err
	}

	// Create setting index
	settingKey := NotificationSettingIndexKey(
		notification.SettingID,
		notification.CreatedAt.UnixNano(),
		notification.ID,
	)
	if err := s.put(ctx, settingKey, []byte(notification.ID)); err != nil {
		return err
	}

	// Create pending index if applicable
	if notification.Status == DeliveryStatusPending || notification.Status == DeliveryStatusRetrying {
		nextRetry := notification.CreatedAt.UnixNano()
		if notification.NextRetry != nil {
			nextRetry = notification.NextRetry.UnixNano()
		}
		pendingKey := NotificationPendingIndexKey(nextRetry, notification.ID)
		if err := s.put(ctx, pendingKey, []byte(notification.ID)); err != nil {
			return err
		}
	}

	// Publish the record last. Cancellation must not leave a visible ID
	// without its pending index: stream replay would treat it as complete
	// and skip delivery. Readers ignore partial/stale index entries.
	return s.put(ctx, NotificationKey(notification.ID), data)
}

// GetNotification returns a notification by ID.
func (s *PebbleStorage) GetNotification(ctx context.Context, id string) (*Notification, error) {
	key := NotificationKey(id)
	data, err := s.get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get notification: %w", err)
	}
	if data == nil {
		return nil, nil
	}

	var notification Notification
	if err := json.Unmarshal(data, &notification); err != nil {
		return nil, fmt.Errorf("failed to unmarshal notification: %w", err)
	}

	return &notification, nil
}

// UpdateNotificationStatus updates a notification's status.
func (s *PebbleStorage) UpdateNotificationStatus(ctx context.Context, id string, status DeliveryStatus, errMsg string) error {
	notification, err := s.GetNotification(ctx, id)
	if err != nil {
		return err
	}
	if notification == nil {
		return fmt.Errorf("notification not found: %s", id)
	}

	oldStatus := notification.Status
	notification.Status = status
	notification.Error = errMsg

	if status == DeliveryStatusSent {
		now := time.Now()
		notification.SentAt = &now
	}

	// Save updated notification
	data, err := json.Marshal(notification)
	if err != nil {
		return fmt.Errorf("failed to marshal notification: %w", err)
	}
	key := NotificationKey(id)
	if err := s.put(ctx, key, data); err != nil {
		return err
	}

	// Update status index (remove old, add new)
	oldStatusKey := NotificationStatusIndexKey(
		string(oldStatus),
		notification.CreatedAt.UnixNano(),
		notification.ID,
	)
	_ = s.store.Delete(ctx, oldStatusKey)

	newStatusKey := NotificationStatusIndexKey(
		string(status),
		notification.CreatedAt.UnixNano(),
		notification.ID,
	)
	if err := s.put(ctx, newStatusKey, []byte(notification.ID)); err != nil {
		return err
	}

	// Remove from pending index if not pending/retrying
	if status != DeliveryStatusPending && status != DeliveryStatusRetrying {
		nextRetry := notification.CreatedAt.UnixNano()
		if notification.NextRetry != nil {
			nextRetry = notification.NextRetry.UnixNano()
		}
		pendingKey := NotificationPendingIndexKey(nextRetry, notification.ID)
		_ = s.store.Delete(ctx, pendingKey)
	}

	return nil
}

// UpdateNotification implements Storage: it stores the notification's
// delivery state and moves its status and pending index entries.
func (s *PebbleStorage) UpdateNotification(ctx context.Context, notification *Notification) error {
	old, err := s.GetNotification(ctx, notification.ID)
	if err != nil {
		return err
	}
	if old == nil {
		return fmt.Errorf("notification not found: %s", notification.ID)
	}
	data, err := json.Marshal(notification)
	if err != nil {
		return fmt.Errorf("failed to marshal notification: %w", err)
	}
	if err := s.put(ctx, NotificationKey(notification.ID), data); err != nil {
		return err
	}
	_ = s.store.Delete(ctx, NotificationStatusIndexKey(string(old.Status), old.CreatedAt.UnixNano(), old.ID))
	_ = s.store.Delete(ctx, NotificationPendingIndexKey(pendingTime(old), old.ID))
	if err := s.put(ctx, NotificationStatusIndexKey(string(notification.Status), notification.CreatedAt.UnixNano(), notification.ID), []byte(notification.ID)); err != nil {
		return err
	}
	if notification.Status == DeliveryStatusPending || notification.Status == DeliveryStatusRetrying {
		return s.put(ctx, NotificationPendingIndexKey(pendingTime(notification), notification.ID), []byte(notification.ID))
	}
	return nil
}

// pendingTime is the time a pending notification is due: its next retry,
// or its creation when it was never attempted.
func pendingTime(n *Notification) int64 {
	if n.NextRetry != nil {
		return n.NextRetry.UnixNano()
	}
	return n.CreatedAt.UnixNano()
}

// ListNotifications returns notifications matching the filter.
func (s *PebbleStorage) ListNotifications(ctx context.Context, filter *NotificationsFilter) ([]*Notification, error) {
	var prefix []byte

	// Determine which index to use. The status index holds one status; the
	// filters below apply whichever is read.
	byStatus := filter != nil && filter.SettingID == "" && len(filter.Status) == 1
	if filter != nil && filter.SettingID != "" {
		prefix = NotificationSettingIndexKeyPrefix(filter.SettingID)
	} else if byStatus {
		prefix = NotificationStatusIndexKeyPrefix(string(filter.Status[0]))
	} else {
		prefix = NotificationKeyPrefix()
	}

	var notifications []*Notification
	count := 0
	offset := 0
	if filter != nil {
		offset = filter.Offset
	}
	limit := 100
	if filter != nil && filter.Limit > 0 {
		limit = filter.Limit
	}

	err := s.store.Iterate(ctx, prefix, func(key, value []byte) bool {
		// Check limit
		if len(notifications) >= limit {
			return false
		}

		var notification *Notification
		var loadErr error

		// If using index, value is the notification ID
		if byStatus || (filter != nil && filter.SettingID != "") {
			notification, loadErr = s.GetNotification(ctx, string(value))
		} else {
			notification = &Notification{}
			loadErr = json.Unmarshal(value, notification)
		}

		if loadErr != nil || notification == nil {
			return true // Skip invalid entries
		}
		// An interrupted creation can leave indexes without a record, or
		// indexes at an earlier attempt's creation time. Only the published
		// record's exact current index is visible to pagination.
		if filter != nil && filter.SettingID != "" {
			if !bytes.Equal(key, NotificationSettingIndexKey(notification.SettingID, notification.CreatedAt.UnixNano(), notification.ID)) {
				return true
			}
		} else if byStatus {
			if !bytes.Equal(key, NotificationStatusIndexKey(string(notification.Status), notification.CreatedAt.UnixNano(), notification.ID)) {
				return true
			}
		}

		// Apply filters
		if filter != nil {
			if len(filter.Status) > 0 && !slices.Contains(filter.Status, notification.Status) {
				return true
			}
			if len(filter.EventTypes) > 0 && !slices.Contains(filter.EventTypes, notification.EventType) {
				return true
			}
			if filter.FromTime != nil && notification.CreatedAt.Before(*filter.FromTime) {
				return true
			}
			if filter.ToTime != nil && notification.CreatedAt.After(*filter.ToTime) {
				return true
			}
		}
		if count < offset {
			count++
			return true
		}

		notifications = append(notifications, notification)
		count++
		return true
	})

	if err != nil {
		return nil, fmt.Errorf("failed to list notifications: %w", err)
	}

	return notifications, nil
}

// GetPendingNotifications returns pending notifications ready for retry.
func (s *PebbleStorage) GetPendingNotifications(ctx context.Context, limit int) ([]*Notification, error) {
	prefix := NotificationPendingIndexKeyPrefix()
	now := time.Now().UnixNano()

	var notifications []*Notification

	err := s.store.Iterate(ctx, prefix, func(key, value []byte) bool {
		if len(notifications) >= limit {
			return false
		}

		notification, err := s.GetNotification(ctx, string(value))
		if err != nil || notification == nil {
			return true
		}
		if notification.Status != DeliveryStatusPending && notification.Status != DeliveryStatusRetrying {
			return true
		}
		if !bytes.Equal(key, NotificationPendingIndexKey(pendingTime(notification), notification.ID)) {
			return true
		}

		// Check if retry time has passed
		retryTime := notification.CreatedAt.UnixNano()
		if notification.NextRetry != nil {
			retryTime = notification.NextRetry.UnixNano()
		}

		if retryTime <= now {
			notifications = append(notifications, notification)
		}

		return true
	})

	if err != nil {
		return nil, fmt.Errorf("failed to get pending notifications: %w", err)
	}

	return notifications, nil
}

// SaveDeliveryHistory saves delivery history.
func (s *PebbleStorage) SaveDeliveryHistory(ctx context.Context, history *DeliveryHistory) error {
	data, err := json.Marshal(history)
	if err != nil {
		return fmt.Errorf("failed to marshal history: %w", err)
	}

	key := NotificationHistoryKey(history.NotificationID, history.Attempt)
	return s.put(ctx, key, data)
}

// GetDeliveryHistory returns delivery history for a notification.
func (s *PebbleStorage) GetDeliveryHistory(ctx context.Context, notificationID string) ([]*DeliveryHistory, error) {
	prefix := NotificationHistoryKeyPrefix(notificationID)

	var history []*DeliveryHistory

	err := s.store.Iterate(ctx, prefix, func(key, value []byte) bool {
		var h DeliveryHistory
		if err := json.Unmarshal(value, &h); err != nil {
			return true // Skip invalid entries
		}
		history = append(history, &h)
		return true
	})

	if err != nil {
		return nil, fmt.Errorf("failed to get delivery history: %w", err)
	}

	return history, nil
}

// GetStats returns notification statistics for a setting.
func (s *PebbleStorage) GetStats(ctx context.Context, settingID string) (*NotificationStats, error) {
	key := NotificationStatsKey(settingID)
	data, err := s.get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("failed to get stats: %w", err)
	}
	if data == nil {
		return &NotificationStats{SettingID: settingID}, nil
	}

	var stats NotificationStats
	if err := json.Unmarshal(data, &stats); err != nil {
		return nil, fmt.Errorf("failed to unmarshal stats: %w", err)
	}

	return &stats, nil
}

// IncrementStats increments notification statistics.
func (s *PebbleStorage) IncrementStats(ctx context.Context, settingID string, success bool, deliveryMs int64) error {
	stats, err := s.GetStats(ctx, settingID)
	if err != nil {
		return err
	}

	now := time.Now()
	if success {
		stats.TotalSent++
		stats.LastSentAt = &now

		// Update average delivery time
		total := float64(stats.TotalSent + stats.TotalFailed)
		if total > 0 {
			stats.AvgDeliveryMs = ((stats.AvgDeliveryMs * (total - 1)) + float64(deliveryMs)) / total
		}
	} else {
		stats.TotalFailed++
		stats.LastFailedAt = &now
	}

	// Update success rate
	total := stats.TotalSent + stats.TotalFailed
	if total > 0 {
		stats.SuccessRate = float64(stats.TotalSent) / float64(total) * 100
	}

	data, err := json.Marshal(stats)
	if err != nil {
		return fmt.Errorf("failed to marshal stats: %w", err)
	}

	key := NotificationStatsKey(settingID)
	return s.put(ctx, key, data)
}

// CleanupOldHistory removes delivery history older than the given time. It
// deletes while it reads, so a large backlog is not held in memory, and
// stops at a failed delete or when ctx ends. The count is of the records
// removed, also with an error.
func (s *PebbleStorage) CleanupOldHistory(ctx context.Context, before time.Time) (int64, error) {
	var count int64
	var stopped error
	err := s.store.Iterate(ctx, []byte(prefixNotificationHistory), func(key, value []byte) bool {
		if stopped = ctx.Err(); stopped != nil {
			return false
		}
		var history DeliveryHistory
		if json.Unmarshal(value, &history) != nil || !history.Timestamp.Before(before) {
			return true
		}
		if stopped = s.removeOld(ctx, key); stopped != nil {
			return false
		}
		count++
		return true
	})
	if err == nil {
		err = stopped
	}
	if err != nil {
		return count, fmt.Errorf("failed to remove old history: %w", err)
	}
	return count, nil
}
