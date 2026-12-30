package fetch

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// Recover brings the database in line with the node and the configuration
// before ingest starts. It is the single recovery entry point after a crash
// or a configuration change; every write it makes goes through the writer.
//
//  1. Reorg: if the newest indexed block is no longer on the node's chain
//     (it reorganized while the indexer was down), roll back to the fork.
//  2. Feature states: record which features (and parts of features, such
//     as records tables) process new blocks (feature.ReconcileUnits).
//  3. Backfill: features and parts enabled after blocks were indexed
//     process the stored blocks they missed, in block order.
//
// enabled lists the enabled units in execution order (Pipeline.Units);
// backfill is a pipeline of them that publishes no events.
func (f *Fetcher) Recover(ctx context.Context, enabled []feature.Unit, backfill *feature.Pipeline) error {
	if err := f.joinRelay(ctx); err != nil {
		return err
	}
	if err := f.recoverReorg(ctx); err != nil {
		return err
	}
	return f.recoverFeatures(ctx, enabled, backfill)
}

// recoverReorg compares the newest indexed block with the node's block at
// the same height and rolls back if they differ. A node that has not reached
// that height yet is not a reorg.
func (f *Fetcher) recoverReorg(ctx context.Context) error {
	latest, err := f.storage.GetLatestHeight(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	stored, err := f.storedBlockHash(ctx, latest)
	if err != nil {
		if errors.Is(err, port.ErrNotFound) {
			return nil
		}
		return err
	}
	onNode, err := f.nodeBlockHash(ctx, latest)
	if err != nil {
		f.logger.Warn("Startup reorg check skipped: node has no block at the indexed height",
			zap.Uint64("height", latest), zap.Error(urlredact.Error(err)))
		return nil
	}
	if onNode == stored {
		return nil
	}
	f.logger.Warn("Indexed head is no longer on the node's chain; rolling back",
		zap.Uint64("height", latest), zap.String("stored", stored.Hex()), zap.String("node", onNode.Hex()))
	fork, err := f.HandleReorg(ctx, latest)
	if err != nil {
		return fmt.Errorf("startup reorg: %w", err)
	}
	f.logger.Info("Rolled back to fork point", zap.Uint64("fork_point", fork))
	return nil
}

func (f *Fetcher) recoverFeatures(ctx context.Context, enabled []feature.Unit, backfill *feature.Pipeline) error {
	fs, ok := f.storage.(port.FeatureStateStore)
	if !ok {
		return nil
	}
	states, err := fs.FeatureStates(ctx)
	if err != nil {
		return err
	}
	latest, err := f.storage.GetLatestHeight(ctx)
	hasData := err == nil
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return err
	}

	writes, jobs, err := feature.ReconcileUnits(enabled, states, latest, hasData)
	if err != nil {
		return err
	}
	reset := map[string]bool{}
	for _, job := range jobs {
		if job.Reset {
			reset[job.Feature] = true
			f.logger.Warn("Rebuilding a part whose definition changed: the data of the new definition is removed and indexed again from the start",
				zap.String("part", job.Feature))
		}
	}
	for name, st := range writes {
		if !st.Active {
			f.logger.Warn("Feature disabled; its data stops at the current height", zap.String("feature", name), zap.Uint64("through", st.Through))
		}
		name, st := name, st
		// A rebuilt part's data is removed in the transaction that records
		// its new definition, so a restart never sees one without the other.
		exec := f.Exec
		if reset[name] {
			exec = f.execState
		}
		if err := exec(ctx, "featureState", func(ctx context.Context) error {
			if reset[name] {
				if err := backfill.ResetPart(ctx, name); err != nil {
					return fmt.Errorf("reset %s: %w", name, err)
				}
			}
			return fs.SetFeatureState(ctx, name, st)
		}); err != nil {
			return err
		}
		delete(reset, name)
	}
	var online []feature.BackfillJob
	for _, job := range jobs {
		if job.Online {
			online = append(online, job)
			continue
		}
		f.logger.Info("Backfilling feature", zap.String("feature", job.Feature), zap.Uint64("from", job.From), zap.Uint64("to", job.To))
		name, def := job.Feature, job.Definition
		if reset[name] {
			// Backfill progress records the new definition, so a rebuild
			// interrupted after its first block resumes instead of
			// resetting again.
			if err := f.execState(ctx, "resetPart", func(ctx context.Context) error { return backfill.ResetPart(ctx, name) }); err != nil {
				return fmt.Errorf("reset %s: %w", name, err)
			}
		}
		progress := func(ctx context.Context, h uint64) error {
			return fs.SetFeatureState(ctx, name, port.FeatureState{Through: h, Definition: def})
		}
		if err := f.Backfill(ctx, backfill.Only(name), job.From, job.To, progress); err != nil {
			return fmt.Errorf("backfill %s: %w", name, err)
		}
		if err := f.Exec(ctx, "featureState", func(ctx context.Context) error {
			return fs.SetFeatureState(ctx, name, port.FeatureState{Active: true, Definition: def})
		}); err != nil {
			return err
		}
	}
	if len(online) > 0 {
		if err := f.startOnlineBackfill(ctx, online, backfill, fs); err != nil {
			return err
		}
	}
	return nil
}

// startOnlineBackfill fills the gaps of order-independent features in the
// background while ingest runs. Each block is one writer command, so live
// indexing commands interleave with it. Progress is recorded with each
// block; after a restart Recover resumes from the gap left. The gap is read
// from the stored state at every step, because a reorganization shortens it
// (rolledBackState). In the declared mode a step is a LogRange of heights,
// read with one log request.
//
// The first stored block is looked up once, before ingest starts. Blocks
// stored below it later are handled by ingest, with the feature on, and a
// rollback stops at a stored block, so it cannot take the first one away
// without also ending the gap below it.
func (f *Fetcher) startOnlineBackfill(setup context.Context, jobs []feature.BackfillJob, backfill *feature.Pipeline, fs port.FeatureStateStore) error {
	var first uint64 // the declared mode reads the node, not stored blocks
	if !f.declared {
		var err error
		if first, err = FirstStoredHeight(setup, f.storage); err != nil {
			return err
		}
	}
	ctx := f.background()
	f.bgWG.Add(1)
	go func() {
		defer f.bgWG.Done()
		for _, job := range jobs {
			if ctx.Err() != nil {
				return
			}
			name := job.Feature
			f.logger.Info("Backfilling feature online", zap.String("feature", name), zap.Uint64("from", job.From), zap.Uint64("to", job.To))
			p := backfill.Only(name)
			for ctx.Err() == nil {
				done, err := f.onlineBackfillStep(ctx, p, fs, name, first)
				if done {
					f.logger.Info("Online backfill done", zap.String("feature", name))
					break
				}
				if err == nil || errors.Is(err, errOutsideGap) || ctx.Err() != nil {
					continue
				}
				if errors.Is(err, errUnusableGap) {
					f.logger.Error("Online backfill stopped; the feature stays incomplete", zap.String("feature", name), zap.Error(err))
					break
				}
				f.logger.Warn("Online backfill failed; retrying", zap.String("feature", name), zap.Error(urlredact.Error(err)))
				if sleepCtx(ctx, f.config.RetryDelay) != nil {
					return
				}
			}
		}
	}()
	return nil
}

// onlineBackfillStep backfills the next step of name's gap, reading no
// block below first; done reports that no gap is left. A step of several
// blocks commits them one by one, so after a failure the next step begins
// after the progress stored with them, processing no block twice (an
// order-independent feature may still count, as receipts.totals does).
func (f *Fetcher) onlineBackfillStep(ctx context.Context, p *feature.Pipeline, fs port.FeatureStateStore, name string, first uint64) (done bool, err error) {
	states, err := fs.FeatureStates(ctx)
	if err != nil {
		return false, err
	}
	gap := states[name].Gap
	if gap == nil {
		return true, nil
	}
	h := max(gap.From, first)
	if h > gap.To {
		// The step could not move the gap, and would be tried forever.
		return false, fmt.Errorf("%w: gap %d..%d, first stored block %d", errUnusableGap, gap.From, gap.To, first)
	}
	end := h
	if f.declared {
		end = min(gap.To, h+LogRange-1)
	}
	admit := func(ctx context.Context, h uint64) error {
		states, err := fs.FeatureStates(ctx)
		if err != nil {
			return err
		}
		if g := states[name].Gap; g == nil || h > g.To {
			return errOutsideGap
		}
		return nil
	}
	progress := func(ctx context.Context, h uint64) error {
		states, err := fs.FeatureStates(ctx)
		if err != nil {
			return err
		}
		st := states[name]
		switch {
		case st.Gap == nil:
			return nil
		case h >= st.Gap.To:
			st.Gap = nil
		default:
			st.Gap = &port.BlockRange{From: h + 1, To: st.Gap.To}
		}
		return fs.SetFeatureState(ctx, name, st)
	}
	return false, f.backfill(ctx, p, h, end, progress, admit)
}

// background returns the context of the fetcher's background work, which
// Close cancels.
func (f *Fetcher) background() context.Context {
	f.bgOnce.Do(func() { f.bgCtx, f.bgCancel = context.WithCancel(context.Background()) })
	return f.bgCtx
}

// WaitBackground waits for background work (online backfill) to finish. It
// is meant for tests and tooling.
func (f *Fetcher) WaitBackground() { f.bgWG.Wait() }
