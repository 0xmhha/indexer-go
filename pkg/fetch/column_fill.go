package fetch

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// A store may hold rows stored before the columns list filters compare
// (port.ColumnFiller). This job fills them beside ingest: each step is one
// writer command, so no block is written or rolled back while it runs, and
// the job pauses between steps so queued blocks go first. The store records
// the progress, so a restart continues.

const (
	// columnFillRows bounds the rows of each table one step fills.
	columnFillRows = 500
	// columnFillPause is the least pause between steps.
	columnFillPause = 100 * time.Millisecond
	// columnFillRetry is the pause after a failed or a waiting step.
	columnFillRetry = 10 * time.Second
	// columnFillReport is how often the progress is logged.
	columnFillReport = time.Minute
)

// columnFillTiming is the job's pauses.
type columnFillTiming struct{ pause, retry time.Duration }

// StartColumnFill starts filling the filter columns in the background when
// the storage holds rows without them. It does nothing in the declared
// mode. stop cancels the job and waits for it; call it before Close.
func (f *Fetcher) StartColumnFill(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var job sync.WaitGroup
	job.Go(func() {
		f.fillColumns(ctx, columnFillTiming{pause: columnFillPause, retry: columnFillRetry})
	})
	return func() {
		cancel()
		job.Wait()
	}
}

// fillColumns runs the steps until the storage needs no more or ctx ends. A
// failed step is logged and tried again; ingest is never stopped.
func (f *Fetcher) fillColumns(ctx context.Context, timing columnFillTiming) {
	filler, ok := f.storage.(port.ColumnFiller)
	if !ok || f.declared {
		return
	}
	var rows int
	var waiting bool
	reported := time.Now()
	for ctx.Err() == nil {
		var step port.ColumnFillStep
		var held time.Duration
		err := f.Exec(ctx, "fillFilterColumns", func(ctx context.Context) (err error) {
			started := time.Now()
			step, err = filler.FillFilterColumns(ctx, columnFillRows)
			held = time.Since(started)
			return err
		})
		if ctx.Err() != nil || errors.Is(err, ErrWriterClosed) {
			return
		}
		// Ingest gets the writer at least as long as the step held it.
		pause := max(timing.pause, held)
		switch {
		case err != nil:
			f.logger.Warn("Filling filter columns failed; retrying", zap.Error(urlredact.Error(err)))
			pause = timing.retry
		case step.State == port.ColumnFillNone:
			return
		case step.State == port.ColumnFillWaiting:
			if !waiting {
				waiting = true
				f.logger.Info("Filter columns are filled once old rollback records have expired", zap.Uint64("through", step.End))
			}
			pause = timing.retry
		case step.State == port.ColumnFillIncomplete:
			f.logger.Warn("Filter columns stay incomplete: stored rows cannot be decoded",
				zap.Uint64("rows_filled", uint64(rows+step.Rows)), zap.Uint64("damaged_rows", step.Damaged), zap.Uint64("through", step.End))
			return
		case step.State == port.ColumnFillDone:
			f.logger.Info("Filter columns filled", zap.Int("rows", rows+step.Rows), zap.Uint64("through", step.End))
			return
		default:
			rows += step.Rows
			if time.Since(reported) >= columnFillReport {
				reported = time.Now()
				f.logger.Info("Filling filter columns", zap.Int("rows", rows), zap.Uint64("height", step.Height), zap.Uint64("through", step.End))
			}
		}
		if sleepCtx(ctx, pause) != nil {
			return
		}
	}
}
