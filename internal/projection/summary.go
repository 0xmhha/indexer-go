// Package projection contains independent, block-scoped facts workers. Their
// immutable outputs, cursor and outbox live in the capture namespace, never
// in the existing feature writer's globally ordered undo/outbox.
package projection

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	registry "github.com/0xmhha/indexer-go/pkg/projection"
	"github.com/0xmhha/indexer-go/pkg/source"
	"github.com/0xmhha/indexer-go/pkg/source/facts"
	"github.com/ethereum/go-ethereum/common"
)

// Summary is the name of the summary worker and its cursor, and
// SummaryDefinition is the definition that cursor is kept under.
const (
	Summary           = "execution.summary.v1"
	SummaryDefinition = "evm-commitments-summary-v1"
)

// pollInterval is the longest wait for new data.
const pollInterval = 50 * time.Millisecond

type SummaryOutput struct {
	Block             model.FeedBlock `json:"block"`
	Transactions      int             `json:"transactions"`
	Receipts          int             `json:"receipts"`
	Successful        int             `json:"successful"`
	Failed            int             `json:"failed"`
	Logs              int             `json:"logs"`
	ContractCreations int             `json:"contractCreations"`
	GasUsed           uint64          `json:"gasUsed"`
}

// RunSummary writes one SummaryOutput per captured block until ctx ends or
// it fails. A signal to wake, which may be nil, ends a wait for new data early.
func RunSummary(ctx context.Context, store *capture.Store, profile chains.BinaryProfile, fresh source.CanonicalReader, wake *registry.Waker) error {
	return runSummary(ctx, store, profile, fresh, func(ctx context.Context) error {
		return wake.Wait(ctx, pollInterval)
	})
}

// runSummary is RunSummary with the wait between two reads of the state.
func runSummary(ctx context.Context, store *capture.Store, profile chains.BinaryProfile, fresh source.CanonicalReader, wait func(context.Context) error) error {
	if store == nil || profile == nil || fresh == nil {
		return model.ErrCaptureInvalid
	}
	for restarts := 0; ctx.Err() == nil; restarts++ {
		if restarts > 64 {
			return capture.ErrRebuildRequired
		}
		cursor, e := store.InitializeWorker(ctx, Summary, SummaryDefinition)
		if e != nil {
			return e
		}
		src, e := facts.New(ctx, facts.Config{Store: store, Profile: profile, Canonical: fresh, Consumer: Summary})
		if e == capture.ErrStale {
			continue
		}
		if e != nil {
			return e
		}
		if src.Epoch() != cursor.Epoch {
			continue
		}
		e = runEpoch(ctx, store, src, cursor, wait)
		if e == capture.ErrStale || e == capture.ErrCanonical {
			// Canonical mismatch is resolved only by the capture supervisor. Do not
			// skip ahead, forge a new epoch or spin fresh RPCs on an obsolete fork.
			deadline := time.Now().Add(2 * time.Minute)
			changed := false
			for time.Now().Before(deadline) {
				st, err := store.State(ctx)
				if err != nil {
					e = err
					break
				}
				if st.Generation != src.Epoch() {
					changed = true
					break
				}
				if err = wait(ctx); err != nil {
					e = err
					break
				}
			}
			if changed {
				continue
			}
		}
		return e
	}
	return ctx.Err()
}
func runEpoch(ctx context.Context, store *capture.Store, src *facts.Source, cursor capture.WorkerCursor, wait func(context.Context) error) error {
	if cursor.Through.Number == math.MaxUint64 {
		return model.ErrCaptureInvalid
	}
	next := cursor.Through.Number + 1
	for ctx.Err() == nil {
		head, e := src.Head(ctx)
		if e != nil {
			return e
		}
		if next > head {
			if e = wait(ctx); e != nil {
				return e
			}
			continue
		}
		block, rs, e := src.BlockWithReceipts(ctx, next)
		if e != nil {
			return e
		}
		in, e := src.ProjectionInput(ctx, block)
		if e != nil {
			return e
		}
		value := SummaryOutput{Block: in.Identity.Block, Transactions: len(block.Transactions), Receipts: len(rs), GasUsed: block.GasUsed}
		for _, r := range rs {
			if r.Status == 1 {
				value.Successful++
			} else {
				value.Failed++
			}
			value.Logs += len(r.Logs)
			if r.ContractAddress != nil && *r.ContractAddress != (common.Address{}) {
				value.ContractCreations++
			}
		}
		data, e := json.Marshal(value)
		if e != nil {
			return e
		}
		if e = store.CommitWorker(ctx, Summary, SummaryDefinition, src.Epoch(), in.Identity, data); e != nil {
			return e
		}
		if next == math.MaxUint64 {
			return model.ErrCaptureInvalid
		}
		next++
	}
	return ctx.Err()
}
