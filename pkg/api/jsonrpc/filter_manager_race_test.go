package jsonrpc

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

const filterRaceRounds = 200

// TestGetFilterReturnsSnapshot: what GetFilter returns is a copy, so changing
// it does not change the filter the manager keeps.
func TestGetFilterReturnsSnapshot(t *testing.T) {
	fm := NewFilterManager(t.Context(), time.Minute)
	t.Cleanup(fm.Close)
	t.Cleanup(fm.Close)
	id := mustNewFilter(t, fm, LogFilterType, &port.LogFilter{}, 5, false)

	first, ok := fm.GetFilter(id)
	require.True(t, ok)
	first.LastPollBlock = 99
	first.LastPollHash = common.Hash{1}

	second, ok := fm.GetFilter(id)
	require.True(t, ok)
	require.EqualValues(t, 5, second.LastPollBlock)
	require.Equal(t, common.Hash{}, second.LastPollHash)
}

// TestConcurrentPollAndSetPollPointHasNoRace: polling a filter while another
// request records a poll point is race free (run with -race).
func TestConcurrentPollAndSetPollPointHasNoRace(t *testing.T) {
	fm := NewFilterManager(t.Context(), time.Minute)
	t.Cleanup(fm.Close)
	t.Cleanup(fm.Close)
	id := mustNewFilter(t, fm, LogFilterType, &port.LogFilter{}, 0, false)
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for n := uint64(0); n <= 2; n++ {
		require.NoError(t, db.SetBlock(context.Background(), testModelBlock(n, 0xaa)))
	}
	require.NoError(t, db.SetLatestHeight(context.Background(), 2))

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range filterRaceRounds {
				_, _, _, err := fm.GetLogsSinceLastPoll(context.Background(), db, id)
				require.NoError(t, err)
			}
		})
		wg.Go(func() {
			for i := range filterRaceRounds {
				fm.SetPollPoint(id, uint64(i), common.Hash{byte(i)})
			}
		})
	}
	wg.Wait()
}
