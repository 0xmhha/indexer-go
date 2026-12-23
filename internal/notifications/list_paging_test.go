package notifications

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// listService is a service over a real store, whose keys are ordered, with n
// settings of alice; every second one is disabled.
func listService(t *testing.T, n int) Service {
	t.Helper()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	var kv port.KVStore = db
	st := NewPebbleStorage(kv)
	cfg := DefaultConfig()
	cfg.OperatorLabels = []string{"ops"}
	ctx := context.Background()
	for i := range n {
		s := hookSetting(fmt.Sprintf("s%02d", i))
		s.ID, s.Owner, s.Enabled = s.Name, "alice", i%2 == 0
		require.NoError(t, st.SaveSetting(ctx, s))
		require.NoError(t, st.SaveNotification(ctx, &Notification{ID: "n" + s.ID, SettingID: s.ID, Status: DeliveryStatusFailed}))
	}
	return NewService(cfg, st, events.NewEventBus(1, 1), zap.NewNop())
}

// TestNegativePageValuesReadFromTheStart: a negative offset or limit is read
// as none given, for the keys that see their own settings and for operators.
func TestNegativePageValuesReadFromTheStart(t *testing.T) {
	ctx := context.Background()
	svc := listService(t, 3)
	for _, caller := range []string{"alice", "ops"} {
		for _, page := range [][2]int{{-1, 0}, {-1, 2}, {0, -1}, {-5, -5}} {
			offset, limit := page[0], page[1]
			want := 3
			if limit > 0 {
				want = limit
			}
			settings, err := ForCaller(svc, caller).ListSettings(ctx, &SettingsFilter{Offset: offset, Limit: limit})
			require.NoError(t, err)
			assert.Len(t, settings, want, "%s settings %v", caller, page)
			sent, err := ForCaller(svc, caller).ListNotifications(ctx, &NotificationsFilter{Offset: offset, Limit: limit})
			require.NoError(t, err)
			assert.Len(t, sent, want, "%s notifications %v", caller, page)
		}
	}
}

// TestSettingPagesCountMatchingSettings: the offset of a filtered list counts
// the settings the filter keeps, so its pages make up the whole list.
func TestSettingPagesCountMatchingSettings(t *testing.T) {
	ctx := context.Background()
	svc := listService(t, 10)
	enabled := true
	for _, caller := range []string{"alice", "ops"} {
		var got []string
		for offset := 0; offset < 6; offset += 2 {
			page, err := ForCaller(svc, caller).ListSettings(ctx, &SettingsFilter{Enabled: &enabled, Offset: offset, Limit: 2})
			require.NoError(t, err)
			for _, s := range page {
				got = append(got, s.ID)
			}
		}
		assert.Equal(t, []string{"s00", "s02", "s04", "s06", "s08"}, got, caller)
	}
}

// TestNotificationListAppliesEveryFilter: status and event types select
// notifications whichever index the list is read from.
func TestNotificationListAppliesEveryFilter(t *testing.T) {
	ctx := context.Background()
	svc := listService(t, 1).(*NotificationService)
	statuses := []DeliveryStatus{DeliveryStatusPending, DeliveryStatusSent, DeliveryStatusFailed}
	types := []EventType{EventTypeBlock, EventTypeTransaction}
	for i := range 12 {
		require.NoError(t, svc.storage.SaveNotification(ctx, &Notification{
			ID: fmt.Sprintf("m%02d", i), SettingID: "s00", Status: statuses[i%3], EventType: types[i%2],
			CreatedAt: time.Unix(int64(1000+i), 0),
		}))
	}
	for _, caller := range []string{"alice", "ops"} {
		for _, setting := range []string{"", "s00"} {
			list := func(f NotificationsFilter) []*Notification {
				f.SettingID = setting
				got, err := ForCaller(svc, caller).ListNotifications(ctx, &f)
				require.NoError(t, err)
				return got
			}
			name := caller + "/" + setting
			for _, wanted := range [][]DeliveryStatus{statuses[:1], statuses[:2]} {
				got := list(NotificationsFilter{Status: wanted})
				assert.Len(t, got, 4*len(wanted), name)
				for _, n := range got {
					assert.Contains(t, wanted, n.Status, name)
				}
			}
			got := list(NotificationsFilter{Status: statuses[:1], EventTypes: types[:1]})
			assert.Len(t, got, 2, name)
			first := list(NotificationsFilter{Status: statuses[:2], Limit: 5})
			rest := list(NotificationsFilter{Status: statuses[:2], Limit: 5, Offset: 5})
			assert.Len(t, append(first, rest...), 8, name)
		}
	}
}

// TestExtremePagesOfOneSetting: page values at the ends of their range read
// what the store holds, of a setting with more notifications than the default
// limit.
func TestExtremePagesOfOneSetting(t *testing.T) {
	ctx := context.Background()
	svc := listService(t, 1).(*NotificationService)
	const stored = 150 // listService stores one
	for i := range stored - 1 {
		require.NoError(t, svc.storage.SaveNotification(ctx, &Notification{
			ID: fmt.Sprintf("m%03d", i), SettingID: "s00", Status: DeliveryStatusSent, CreatedAt: time.Unix(int64(1000+i), 0),
		}))
	}
	for _, caller := range []string{"alice", "ops"} {
		for _, c := range []struct{ offset, limit, want int }{
			{1, math.MaxInt, stored - 1},
			{math.MaxInt, math.MaxInt, 0},
			{-20, 30, 30},
			{math.MinInt, 30, 30},
		} {
			got, err := ForCaller(svc, caller).ListNotifications(ctx, &NotificationsFilter{SettingID: "s00", Offset: c.offset, Limit: c.limit})
			require.NoError(t, err)
			assert.Len(t, got, c.want, "%s offset %d limit %d", caller, c.offset, c.limit)
		}
	}
}
