package notifications

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scanKV is an in-memory store with the bounded scan of port.KV.
type scanKV struct{ values map[string][]byte }

func (s scanKV) Put(_ context.Context, key, value []byte) error {
	s.values[string(key)] = bytes.Clone(value)
	return nil
}

func (s scanKV) Get(_ context.Context, key []byte) ([]byte, error) { return s.values[string(key)], nil }

func (s scanKV) Delete(_ context.Context, key []byte) error {
	delete(s.values, string(key))
	return nil
}

func (s scanKV) Iterate(ctx context.Context, prefix []byte, fn func(key, value []byte) bool) error {
	for _, k := range slices.Sorted(maps.Keys(s.values)) {
		if bytes.HasPrefix([]byte(k), prefix) && !fn([]byte(k), s.values[k]) {
			return nil
		}
	}
	return ctx.Err()
}

func (s scanKV) Scan(ctx context.Context, lower, upper []byte, reverse bool, fn func(key, value []byte) bool) error {
	keys := slices.Sorted(maps.Keys(s.values))
	if reverse {
		slices.Reverse(keys)
	}
	for _, k := range keys {
		if k >= string(lower) && (upper == nil || k < string(upper)) && !fn([]byte(k), s.values[k]) {
			return nil
		}
	}
	return ctx.Err()
}

func newScanStorage() (*PebbleStorage, scanKV) {
	kv := scanKV{values: map[string][]byte{}}
	return NewPebbleStorage(kv), kv
}

// walk reads every page and returns the ids, calling between after each page
// but the last.
func walk[T any](t *testing.T, page func(after string) ([]T, string, error), id func(T) string,
	between func(n int)) []string {
	t.Helper()
	var ids []string
	after := ""
	for n := 0; n < 10_000; n++ {
		items, next, err := page(after)
		require.NoError(t, err)
		for _, item := range items {
			ids = append(ids, id(item))
		}
		if next == "" {
			return ids
		}
		after = next
		between(n)
	}
	t.Fatal("the pages do not end")
	return nil
}

func savePageSetting(t *testing.T, s *PebbleStorage, id, owner string) {
	t.Helper()
	require.NoError(t, s.SaveSetting(context.Background(), &NotificationSetting{
		ID: id, Owner: owner, Type: NotificationTypeWebhook, Enabled: true}))
}

func savePageNotification(t *testing.T, s *PebbleStorage, setting, id string, second int64, status DeliveryStatus) {
	t.Helper()
	require.NoError(t, s.SaveNotification(context.Background(), &Notification{
		ID: id, SettingID: setting, Status: status, EventType: EventTypeBlock, CreatedAt: time.Unix(second, 0)}))
}

func TestPageSettingsWhileEntriesChange(t *testing.T) {
	ctx := context.Background()
	s, _ := newScanStorage()
	for i := range 7 {
		savePageSetting(t, s, fmt.Sprintf("a%d", i), "alice")
		savePageSetting(t, s, fmt.Sprintf("a%d-bob", i), "bob")
	}
	owner := "alice"
	ids := walk(t, func(after string) ([]*NotificationSetting, string, error) {
		return s.pageSettings(ctx, SettingsFilter{}, pageQuery{owner: &owner, after: after, limit: 2})
	}, func(n *NotificationSetting) string { return n.ID }, func(n int) {
		if n != 0 {
			return
		}
		require.NoError(t, s.DeleteSetting(ctx, "a0")) // already read
		require.NoError(t, s.DeleteSetting(ctx, "a5")) // not yet read
		savePageSetting(t, s, "a00", "alice")          // before the cursor
		savePageSetting(t, s, "a9", "alice")           // after it
	})
	assert.Equal(t, []string{"a0", "a1", "a2", "a3", "a4", "a6", "a9"}, ids)
}

func TestPageNotificationsWhileEntriesChange(t *testing.T) {
	ctx := context.Background()
	s, kv := newScanStorage()
	for _, setting := range []string{"s1", "s2", "s3"} {
		for i := range 4 {
			savePageNotification(t, s, setting, fmt.Sprintf("%s-%d", setting, i), int64(100+i), DeliveryStatusSent)
		}
	}
	ids := walk(t, func(after string) ([]*Notification, string, error) {
		return s.pageNotifications(ctx, NotificationsFilter{SettingID: "s2"}, pageQuery{after: after, limit: 2})
	}, func(n *Notification) string { return n.ID }, func(n int) {
		if n != 0 {
			return
		}
		require.NoError(t, kv.Delete(ctx, NotificationKey("s2-1"))) // not yet read
		savePageNotification(t, s, "s2", "s2-new", 200, DeliveryStatusSent)
	})
	assert.Equal(t, []string{"s2-3", "s2-2", "s2-0"}, ids)
}

// A filter that keeps few entries reads a bounded number per page and says
// where to go on.
func TestPageNotificationsReadsABoundedNumber(t *testing.T) {
	ctx := context.Background()
	s, _ := newScanStorage()
	savePageNotification(t, s, "s", "old", 1, DeliveryStatusFailed)
	for i := range maxScannedPerPage + 5 {
		savePageNotification(t, s, "s", fmt.Sprintf("n%05d", i), int64(10+i), DeliveryStatusSent)
	}
	filter := NotificationsFilter{SettingID: "s", Status: []DeliveryStatus{DeliveryStatusFailed}}
	first, next, err := s.pageNotifications(ctx, filter, pageQuery{limit: 20})
	require.NoError(t, err)
	assert.Empty(t, first)
	require.NotEmpty(t, next)
	second, next, err := s.pageNotifications(ctx, filter, pageQuery{after: next, limit: 20})
	require.NoError(t, err)
	assert.Empty(t, next)
	require.Len(t, second, 1)
	assert.Equal(t, "old", second[0].ID)
}

func TestPageRefusalsAndUnreadableRecords(t *testing.T) {
	ctx := context.Background()
	s, kv := newScanStorage()
	savePageSetting(t, s, "s", "")
	savePageNotification(t, s, "s", "n", 1, DeliveryStatusSent)

	// An index entry without its record is of a creation that did not
	// finish.
	require.NoError(t, kv.Put(ctx, NotificationSettingIndexKey("s", 5, "gone"), []byte("gone")))
	list, _, err := s.pageNotifications(ctx, NotificationsFilter{SettingID: "s"}, pageQuery{limit: 20})
	require.NoError(t, err)
	assert.Len(t, list, 1)

	for _, after := range []string{"!", encodeCursor("x"), encodeCursor("other/00000000000000000001/n")} {
		_, _, err := s.pageNotifications(ctx, NotificationsFilter{SettingID: "s"}, pageQuery{after: after, limit: 1})
		assert.ErrorIs(t, err, ErrBadCursor, after)
	}
	_, _, err = s.pageDeliveryHistory(ctx, "n", pageQuery{after: encodeCursor("x"), limit: 1})
	assert.ErrorIs(t, err, ErrBadCursor)

	require.NoError(t, kv.Put(ctx, NotificationKey("n"), []byte("{")))
	require.NoError(t, kv.Put(ctx, NotificationSettingKey("t"), []byte("{")))
	require.NoError(t, kv.Put(ctx, NotificationHistoryKey("n", 1), []byte("{")))
	_, _, err = s.pageNotifications(ctx, NotificationsFilter{SettingID: "s"}, pageQuery{limit: 20})
	assert.Error(t, err)
	_, _, err = s.pageSettings(ctx, SettingsFilter{}, pageQuery{limit: 20})
	assert.Error(t, err)
	_, _, err = s.pageDeliveryHistory(ctx, "n", pageQuery{limit: 20})
	assert.Error(t, err)
}
