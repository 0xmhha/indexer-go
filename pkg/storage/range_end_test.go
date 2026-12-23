package storage

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// rangeReadTimeout bounds a read of a two-height range.
const rangeReadTimeout = 2 * time.Second

// A range that ends at the largest height is read once, up to its end.
func TestRangeReadsEndAtTheLargestHeight(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	t.Cleanup(cleanup)
	require.NoError(t, store.SetBlock(context.Background(), modelBlock(createTestBlock(0))))

	const from, to = uint64(math.MaxUint64 - 1), uint64(math.MaxUint64)
	reads := map[string]func(ctx context.Context) (int, error){
		"blocks": func(ctx context.Context) (int, error) {
			blocks, err := store.(interface {
				GetBlocks(context.Context, uint64, uint64) ([]*model.Block, error)
			}).GetBlocks(ctx, from, to)
			return len(blocks), err
		},
		"logs": func(ctx context.Context) (int, error) {
			logs, err := store.(*PebbleStorage).GetLogs(ctx, &port.LogFilter{FromBlock: from, ToBlock: to})
			return len(logs), err
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			count := 0
			go func() {
				n, err := read(context.Background())
				count = n
				done <- err
			}()
			select {
			case err := <-done:
				require.NoError(t, err)
				require.Zero(t, count)
			case <-time.After(rangeReadTimeout):
				t.Fatal("the read did not end")
			}
		})
	}
}
