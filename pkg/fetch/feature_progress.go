package fetch

import (
	"context"
	"errors"
	"fmt"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Feature states name the blocks a feature has processed. A reorganization
// takes blocks away, and a backfill begins at the first block the database
// has; the helpers here keep the states true to both.

// errOutsideGap means an online backfill's block is no longer in the
// feature's gap: a reorganization rolled it back since the step began.
var errOutsideGap = errors.New("fetch: block is outside the backfill gap")

// errUnusableGap means a recorded gap holds no block a backfill can read.
var errUnusableGap = errors.New("fetch: the backfill gap holds no block to read")

// rolledBackState returns st after block h (above genesis) was rolled
// back, and whether it changed. Blocks from h up no longer count as
// processed by a feature that is off or being backfilled, and an online
// backfill leaves them to the live pipeline, which processes the new ones.
func rolledBackState(st port.FeatureState, h uint64) (port.FeatureState, bool) {
	switch {
	case !st.Active && st.Through >= h:
		st.Through = h - 1
	case st.Active && st.Gap != nil && st.Gap.To >= h:
		if st.Gap.From >= h {
			st.Gap = nil
		} else {
			st.Gap = &port.BlockRange{From: st.Gap.From, To: h - 1}
		}
	default:
		return st, false
	}
	return st, true
}

// rollbackFeatureStates applies rolledBackState to every stored feature
// state, inside the transaction that rolls block h back (ctx), so the states
// match the blocks left even when a rollback stops half way.
func (f *Fetcher) rollbackFeatureStates(ctx context.Context, h uint64) error {
	fs, ok := f.storage.(port.FeatureStateStore)
	if !ok {
		return nil
	}
	states, err := fs.FeatureStates(ctx)
	if err != nil {
		return fmt.Errorf("roll back feature states: %w", err)
	}
	for name, st := range states {
		if st, changed := rolledBackState(st, h); changed {
			if err := fs.SetFeatureState(ctx, name, st); err != nil {
				return fmt.Errorf("roll back state of %s: %w", name, err)
			}
		}
	}
	return nil
}

// FirstStoredHeight returns the height of the lowest stored block, above
// genesis when indexing started there, or 0 when there is none or the store
// cannot tell, whatever the configured start height says now.
//
// Pebble reads it from the block records (port.FirstBlockReader). Another
// store is asked for the first block by time: PostgreSQL keeps the time of
// every block in the block's own row, and block times never decrease along
// a chain.
func FirstStoredHeight(ctx context.Context, store any) (uint64, error) {
	var height uint64
	var err error
	switch s := store.(type) {
	case port.FirstBlockReader:
		height, err = s.FirstBlockHeight(ctx)
	case port.HistoricalReader:
		var b *model.Block
		if b, err = s.GetBlockByTimestamp(ctx, 0); err == nil {
			height = b.Number
		}
	}
	if errors.Is(err, port.ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("find the first stored block: %w", err)
	}
	return height, nil
}
