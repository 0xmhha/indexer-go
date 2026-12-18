package fetch

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/source"
)

// preByzantiumAt reports a pre-Byzantium receipt error for one height and
// counts the reads of that height.
type preByzantiumAt struct {
	source.Source
	at    uint64
	calls atomic.Int32
}

func (s *preByzantiumAt) BlockWithReceipts(ctx context.Context, n uint64) (*model.Block, []*model.Receipt, error) {
	if n == s.at {
		s.calls.Add(1)
		return nil, nil, fmt.Errorf("evm: block %d receipt 0: %w", n, chains.ErrPreByzantiumReceipt)
	}
	return s.Source.BlockWithReceipts(ctx, n)
}

// TestPreByzantiumReceiptIsNotRetried: the receipt cannot change on a second
// read, so the block is read once and the range stops below it.
func TestPreByzantiumReceiptIsNotRetried(t *testing.T) {
	h := newChainHarness(t, &Config{NumWorkers: 2, MaxRetries: 3, RetryDelay: time.Millisecond}, nil)
	src := &preByzantiumAt{Source: h.src.Source, at: 3}
	h.f.SetSource(src)

	err := h.f.FetchRange(context.Background(), 0, h.chain.Head())
	require.ErrorIs(t, err, chains.ErrPreByzantiumReceipt)
	require.EqualValues(t, 1, src.calls.Load(), "reads of the block")
	h.requireIndexed(t, 0, 2)
}

// TestRunStopsOnPreByzantiumReceipt: the live loop returns the error instead
// of waiting and trying the same block again.
func TestRunStopsOnPreByzantiumReceipt(t *testing.T) {
	for name, acquisition := range map[string]bool{"live": false, "acquisition": true} {
		t.Run(name, func(t *testing.T) {
			cfg := &Config{NumWorkers: 2, MaxRetries: 1, RetryDelay: time.Millisecond}
			if acquisition {
				cfg.StatePrefetch = true
				cfg.AcquisitionQueue = true
			}
			h := newChainHarness(t, cfg, nil)
			h.f.SetSource(&preByzantiumAt{Source: h.src.Source, at: 3})

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- h.f.Run(ctx) }()
			select {
			case err := <-done:
				require.ErrorIs(t, err, chains.ErrPreByzantiumReceipt)
				h.requireIndexed(t, 0, 2) // every block below the failing height is committed
			case <-time.After(3 * time.Second):
				cancel()
				<-done
				t.Fatal("Run kept retrying the block")
			}
		})
	}
}
