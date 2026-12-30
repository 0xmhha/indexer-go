package notifications

// Keyset pages of settings, notifications and delivery attempts, for JSON-RPC
// version 2. A cursor holds the key of the last entry of a page, so new and
// removed entries move nothing else. Unlike the version 1 lists, a record
// that cannot be read is an error.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// ErrBadCursor refuses an after that is no cursor of the list.
var ErrBadCursor = errors.New("after is not a cursor of this list")

// ErrInvalidSetting matches the errors that refuse what a setting was given
// with, as opposed to failures of the server.
var ErrInvalidSetting = errors.New("invalid notification setting")

// refusedSetting marks a refusal as ErrInvalidSetting and keeps its text.
type refusedSetting struct{ err error }

func (e refusedSetting) Error() string        { return e.err.Error() }
func (e refusedSetting) Unwrap() error        { return e.err }
func (e refusedSetting) Is(target error) bool { return target == ErrInvalidSetting }

var errNoPaging = errors.New("the notification storage cannot page")

// maxScannedPerPage is how many entries one page of notifications reads. A
// filter that keeps few of them then answers a short or empty page with the
// cursor to go on with.
const maxScannedPerPage = 1000

// Pager lists in pages. after is empty for the first page and the returned
// cursor is empty after the last one. The Limit and Offset of a filter are
// not used.
type Pager interface {
	// PageSettings lists settings in the order of their ids.
	PageSettings(ctx context.Context, filter SettingsFilter, after string, limit int) ([]*NotificationSetting, string, error)
	// PageNotifications lists the notifications of the setting the filter
	// names, newest first; an absent or foreign setting has none.
	PageNotifications(ctx context.Context, filter NotificationsFilter, after string, limit int) ([]*Notification, string, error)
	// PageDeliveryHistory lists the attempts of a notification in order.
	PageDeliveryHistory(ctx context.Context, notificationID, after string, limit int) ([]*DeliveryHistory, string, error)
}

var (
	_ Pager = (*NotificationService)(nil)
	_ Pager = operatorView{}
	_ Pager = (*ownedView)(nil)
)

// pageQuery is a page asked for. A nil owner lists every key's settings.
type pageQuery struct {
	owner *string
	after string
	limit int
}

// pagedStorage is the paging of a Storage.
type pagedStorage interface {
	pageSettings(ctx context.Context, filter SettingsFilter, q pageQuery) ([]*NotificationSetting, string, error)
	pageNotifications(ctx context.Context, filter NotificationsFilter, q pageQuery) ([]*Notification, string, error)
	pageDeliveryHistory(ctx context.Context, notificationID string, q pageQuery) ([]*DeliveryHistory, string, error)
}

var _ pagedStorage = (*PebbleStorage)(nil)

// keyScanner is the bounded scan of the indexer's stores (port.KV).
type keyScanner interface {
	Scan(ctx context.Context, lower, upper []byte, reverse bool, fn func(key, value []byte) bool) error
}

func (s *PebbleStorage) scan(ctx context.Context, lower, upper []byte, reverse bool, fn func(key, value []byte) bool) error {
	scanner, ok := s.store.(keyScanner)
	if !ok {
		return errNoPaging
	}
	return scanner.Scan(ctx, lower, upper, reverse, fn)
}

func encodeCursor(position string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(position))
}

// decodeCursor returns the position of after, "" for the first page.
func decodeCursor(after string) (string, error) {
	position, err := base64.RawURLEncoding.DecodeString(after)
	if err != nil || (after != "" && len(position) == 0) {
		return "", ErrBadCursor
	}
	return string(position), nil
}

// readSetting decodes a stored setting.
func readSetting(value []byte) (*NotificationSetting, error) {
	var setting NotificationSetting
	if err := json.Unmarshal(value, &setting); err != nil {
		return nil, fmt.Errorf("failed to unmarshal setting: %w", err)
	}
	return &setting, nil
}

// pageSettings reads the settings after the cursor until the page is full.
// It is not bounded by maxScannedPerPage: the cursor of a cut page would
// name a setting of another key.
func (s *PebbleStorage) pageSettings(ctx context.Context, filter SettingsFilter, q pageQuery) ([]*NotificationSetting, string, error) {
	position, err := decodeCursor(q.after)
	if err != nil {
		return nil, "", err
	}
	prefix := NotificationSettingKeyPrefix()
	lower := prefix
	if position != "" {
		lower = append(NotificationSettingKey(position), 0)
	}
	var out []*NotificationSetting
	var failed error
	more := false
	err = s.scan(ctx, lower, storage.PrefixEnd(prefix), false, func(key, value []byte) bool {
		setting, err := readSetting(value)
		if err != nil {
			// The log names the record; clients do not read it.
			failed = &model.DecodeError{Err: fmt.Errorf("setting key %q: %w", key, err)}
			return false
		}
		if (q.owner != nil && setting.Owner != *q.owner) ||
			(filter.Enabled != nil && setting.Enabled != *filter.Enabled) ||
			(len(filter.Types) > 0 && !slices.ContainsFunc(filter.Types, setting.hasChannel)) {
			return true
		}
		if len(out) == q.limit {
			more = true
			return false
		}
		out = append(out, setting)
		return true
	})
	if err = errors.Join(err, failed); err != nil {
		return nil, "", fmt.Errorf("failed to list settings: %w", err)
	}
	next := ""
	if more {
		next = encodeCursor(out[len(out)-1].ID)
	}
	return out, next, nil
}

// notificationPosition returns the index key a cursor of the notifications
// names, nil for the first page.
func notificationPosition(after, settingID string) ([]byte, error) {
	position, err := decodeCursor(after)
	if err != nil || position == "" {
		return nil, err
	}
	// setting id / creation time / notification id
	parts := strings.SplitN(position, "/", 3)
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" || (settingID != "" && parts[0] != settingID) {
		return nil, ErrBadCursor
	}
	if _, err := strconv.ParseInt(parts[1], 10, 64); err != nil {
		return nil, ErrBadCursor
	}
	return []byte(prefixIdxNotificationSetting + position), nil
}

// pageNotifications reads the setting index backwards. An entry without a
// record, or at another creation time than its record's, is of a creation
// that did not finish and is passed over, as the other lists do.
func (s *PebbleStorage) pageNotifications(ctx context.Context, filter NotificationsFilter, q pageQuery) ([]*Notification, string, error) {
	before, err := notificationPosition(q.after, filter.SettingID)
	if err != nil {
		return nil, "", err
	}
	var (
		out              []*Notification
		last, lastRead   []byte
		failed           error
		scanned          int
		more, outOfReads bool
	)
	visit := func(key, value []byte) bool {
		if scanned == maxScannedPerPage {
			outOfReads = true
			return false
		}
		scanned++
		n, err := s.GetNotification(ctx, string(value))
		if err != nil {
			failed = err
			return false
		}
		if n != nil && bytes.Equal(key, NotificationSettingIndexKey(n.SettingID, n.CreatedAt.UnixNano(), n.ID)) &&
			(len(filter.Status) == 0 || slices.Contains(filter.Status, n.Status)) &&
			(len(filter.EventTypes) == 0 || slices.Contains(filter.EventTypes, n.EventType)) {
			if len(out) == q.limit {
				more = true
				return false
			}
			out, last = append(out, n), key
		}
		lastRead = key
		return true
	}
	prefix := NotificationSettingIndexKeyPrefix(filter.SettingID)
	upper := storage.PrefixEnd(prefix)
	if before != nil {
		upper = before
	}
	if err := errors.Join(s.scan(ctx, prefix, upper, true, visit), failed); err != nil {
		return nil, "", fmt.Errorf("failed to list notifications: %w", err)
	}
	var next []byte
	switch {
	case more:
		next = last
	case outOfReads:
		next = lastRead
	}
	if next == nil {
		return out, "", nil
	}
	return out, encodeCursor(string(next[len(prefixIdxNotificationSetting):])), nil
}

// historyPosition returns the attempt number a cursor of the delivery
// history names, -1 for the first page.
func historyPosition(after string) (int, error) {
	position, err := decodeCursor(after)
	if err != nil || position == "" {
		return -1, err
	}
	attempt, err := strconv.Atoi(position)
	if err != nil || attempt < 0 {
		return 0, ErrBadCursor
	}
	return attempt, nil
}

// pageDeliveryHistory reads the attempts after the cursor's attempt number.
func (s *PebbleStorage) pageDeliveryHistory(ctx context.Context, notificationID string, q pageQuery) ([]*DeliveryHistory, string, error) {
	attempt, err := historyPosition(q.after)
	if err != nil {
		return nil, "", err
	}
	prefix := NotificationHistoryKeyPrefix(notificationID)
	lower := prefix
	if attempt >= 0 {
		lower = append(NotificationHistoryKey(notificationID, attempt), 0)
	}
	var out []*DeliveryHistory
	var failed error
	more := false
	err = s.scan(ctx, lower, storage.PrefixEnd(prefix), false, func(_, value []byte) bool {
		if len(out) == q.limit {
			more = true
			return false
		}
		var h DeliveryHistory
		if err := json.Unmarshal(value, &h); err != nil {
			failed = fmt.Errorf("failed to unmarshal history: %w", err)
			return false
		}
		out = append(out, &h)
		return true
	})
	if err = errors.Join(err, failed); err != nil {
		return nil, "", fmt.Errorf("failed to get delivery history: %w", err)
	}
	next := ""
	if more {
		next = encodeCursor(strconv.Itoa(out[len(out)-1].Attempt))
	}
	return out, next, nil
}

func (s *NotificationService) pages() (pagedStorage, error) {
	paged, ok := s.storage.(pagedStorage)
	if !ok {
		return nil, errNoPaging
	}
	return paged, nil
}

// PageSettings implements Pager.
func (s *NotificationService) PageSettings(ctx context.Context, filter SettingsFilter, after string, limit int) ([]*NotificationSetting, string, error) {
	paged, err := s.pages()
	if err != nil {
		return nil, "", err
	}
	return paged.pageSettings(ctx, filter, pageQuery{after: after, limit: limit})
}

// PageNotifications implements Pager.
func (s *NotificationService) PageNotifications(ctx context.Context, filter NotificationsFilter, after string, limit int) ([]*Notification, string, error) {
	setting, err := s.GetSetting(ctx, filter.SettingID)
	if err != nil {
		return nil, "", err
	}
	if setting == nil {
		return noNotifications(filter.SettingID, after)
	}
	paged, err := s.pages()
	if err != nil {
		return nil, "", err
	}
	return paged.pageNotifications(ctx, filter, pageQuery{after: after, limit: limit})
}

// PageDeliveryHistory implements Pager.
func (s *NotificationService) PageDeliveryHistory(ctx context.Context, notificationID, after string, limit int) ([]*DeliveryHistory, string, error) {
	paged, err := s.pages()
	if err != nil {
		return nil, "", err
	}
	return paged.pageDeliveryHistory(ctx, notificationID, pageQuery{after: after, limit: limit})
}

// noNotifications is the empty page of a setting the caller has none of; a
// wrong cursor is refused as for one it has.
func noNotifications(settingID, after string) ([]*Notification, string, error) {
	_, err := notificationPosition(after, settingID)
	return nil, "", err
}

// pager returns the pages of the service below a view.
func pager(svc Service) (Pager, error) {
	p, ok := svc.(Pager)
	if !ok {
		return nil, errNoPaging
	}
	return p, nil
}

func (v operatorView) PageSettings(ctx context.Context, filter SettingsFilter, after string, limit int) ([]*NotificationSetting, string, error) {
	p, err := pager(v.Service)
	if err != nil {
		return nil, "", err
	}
	return p.PageSettings(ctx, filter, after, limit)
}

func (v operatorView) PageNotifications(ctx context.Context, filter NotificationsFilter, after string, limit int) ([]*Notification, string, error) {
	p, err := pager(v.Service)
	if err != nil {
		return nil, "", err
	}
	return p.PageNotifications(ctx, filter, after, limit)
}

func (v operatorView) PageDeliveryHistory(ctx context.Context, notificationID, after string, limit int) ([]*DeliveryHistory, string, error) {
	p, err := pager(v.Service)
	if err != nil {
		return nil, "", err
	}
	return p.PageDeliveryHistory(ctx, notificationID, after, limit)
}

// pages returns the storage paging of the service below the view.
func (v *ownedView) pages() (pagedStorage, error) {
	svc, ok := v.svc.(*NotificationService)
	if !ok {
		return nil, errNoPaging
	}
	return svc.pages()
}

// PageSettings lists the caller's settings.
func (v *ownedView) PageSettings(ctx context.Context, filter SettingsFilter, after string, limit int) ([]*NotificationSetting, string, error) {
	paged, err := v.pages()
	if err != nil {
		return nil, "", err
	}
	return paged.pageSettings(ctx, filter, pageQuery{owner: &v.owner, after: after, limit: limit})
}

// PageNotifications lists the notifications of one of the caller's
// settings. It reads that setting only, so no other record has an effect.
func (v *ownedView) PageNotifications(ctx context.Context, filter NotificationsFilter, after string, limit int) ([]*Notification, string, error) {
	setting, err := v.owned(ctx, filter.SettingID)
	if err != nil {
		return nil, "", err
	}
	if setting == nil {
		return noNotifications(filter.SettingID, after)
	}
	paged, err := v.pages()
	if err != nil {
		return nil, "", err
	}
	return paged.pageNotifications(ctx, filter, pageQuery{after: after, limit: limit})
}

// PageDeliveryHistory lists the attempts of one of the caller's
// notifications; another key's has none, like an absent one.
func (v *ownedView) PageDeliveryHistory(ctx context.Context, notificationID, after string, limit int) ([]*DeliveryHistory, string, error) {
	n, err := v.ownedNotification(ctx, notificationID)
	if err != nil {
		return nil, "", err
	}
	if n == nil {
		_, err := historyPosition(after)
		return nil, "", err
	}
	p, err := pager(v.svc)
	if err != nil {
		return nil, "", err
	}
	return p.PageDeliveryHistory(ctx, notificationID, after, limit)
}
