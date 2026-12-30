package notifications

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// refusingDeletes is a store whose deletes fail.
type refusingDeletes struct {
	*mockKVStore
	tried int
}

func (s *refusingDeletes) Delete(context.Context, []byte) error {
	s.tried++
	return errors.New("refused")
}

func saveHistory(t *testing.T, st *PebbleStorage, id string, attempt int, at time.Time) {
	t.Helper()
	require.NoError(t, st.SaveDeliveryHistory(context.Background(),
		&DeliveryHistory{NotificationID: id, Attempt: attempt, Timestamp: at}))
}

func TestCleanupOldHistoryRemovesWhatIsPastRetention(t *testing.T) {
	ctx := context.Background()
	kv := newMockKVStore()
	st := NewPebbleStorage(kv)
	now := time.Now()
	saveHistory(t, st, "a", 1, now.Add(-48*time.Hour))
	saveHistory(t, st, "a", 2, now.Add(-time.Hour))
	saveHistory(t, st, "b", 1, now.Add(-48*time.Hour))
	require.NoError(t, kv.Put(ctx, NotificationHistoryKey("c", 1), []byte("unreadable")))
	require.NoError(t, st.SaveNotification(ctx, &Notification{ID: "a", CreatedAt: now.Add(-48 * time.Hour)}))

	count, err := st.CleanupOldHistory(ctx, now.Add(-24*time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	a, err := st.GetDeliveryHistory(ctx, "a")
	require.NoError(t, err)
	require.Len(t, a, 1)
	require.Equal(t, 2, a[0].Attempt)
	b, err := st.GetDeliveryHistory(ctx, "b")
	require.NoError(t, err)
	require.Empty(t, b)
	require.Contains(t, kv.data, string(NotificationHistoryKey("c", 1)), "an unreadable record is kept")
	require.Contains(t, kv.data, string(NotificationKey("a")), "the notification is not history")
}

func TestCleanupOldHistoryStops(t *testing.T) {
	now := time.Now()
	t.Run("at a failing delete", func(t *testing.T) {
		kv := &refusingDeletes{mockKVStore: newMockKVStore()}
		st := NewPebbleStorage(kv)
		saveHistory(t, st, "a", 1, now.Add(-time.Hour))
		saveHistory(t, st, "a", 2, now.Add(-time.Hour))

		count, err := st.CleanupOldHistory(context.Background(), now)
		require.ErrorContains(t, err, "refused")
		require.Zero(t, count)
		require.Equal(t, 1, kv.tried)
	})
	t.Run("when the context ends", func(t *testing.T) {
		st := NewPebbleStorage(newMockKVStore())
		saveHistory(t, st, "a", 1, now.Add(-time.Hour))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		count, err := st.CleanupOldHistory(ctx, now)
		require.ErrorIs(t, err, context.Canceled)
		require.Zero(t, count)
	})
}

// unsyncedDeletes is a store that can delete without waiting for the disk.
type unsyncedDeletes struct {
	*refusingDeletes
	unsynced int
}

func (s *unsyncedDeletes) DeleteUnsynced(ctx context.Context, key []byte) error {
	s.unsynced++
	return s.mockKVStore.Delete(ctx, key)
}

func TestCleanupOldHistoryDoesNotWaitForTheDisk(t *testing.T) {
	kv := &unsyncedDeletes{refusingDeletes: &refusingDeletes{mockKVStore: newMockKVStore()}}
	st := NewPebbleStorage(kv)
	now := time.Now()
	saveHistory(t, st, "a", 1, now.Add(-time.Hour))

	count, err := st.CleanupOldHistory(context.Background(), now)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	require.Equal(t, 1, kv.unsynced)
	require.Zero(t, kv.tried)
}

func TestCleanupNeedsARetention(t *testing.T) {
	for retention, kept := range map[time.Duration]int{-time.Hour: 1, 0: 1, time.Minute: 0} {
		cfg := DefaultConfig()
		cfg.Storage.HistoryRetention = retention
		st := NewPebbleStorage(newMockKVStore())
		saveHistory(t, st, "a", 1, time.Now().Add(-time.Hour))
		svc := NewService(cfg, st, nil, zap.NewNop())
		svc.ctx = context.Background()

		svc.cleanupHistory()

		left, err := st.GetDeliveryHistory(context.Background(), "a")
		require.NoError(t, err)
		require.Len(t, left, kept, retention)
	}
}
