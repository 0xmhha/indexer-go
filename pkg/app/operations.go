package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/observation"
	"github.com/0xmhha/indexer-go/internal/opsguard"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/window"
)

// operations watches the process's capacity (operations.capacity) and
// statistics (operations.observation). The root App owns the monitor and the
// observation runtime; the App of a chain borrows them and detaches only its
// own store.
type operations struct {
	// monitor halts the process on capacity; only the root App has one.
	monitor *opsguard.Monitor
	// observation samples statistics; owned says that this App starts and
	// stops it.
	observation *observation.Runtime
	owned       bool
	// rawObserver receives raw window usage (nil: nothing does). It is set
	// before Run starts the sessions that report it.
	rawObserver func(window.Usage)
	// statsDetach stops the monitor or the observation runtime sampling this
	// App's PostgreSQL store (nil: not sampled).
	statsDetach func()

	haltMu  sync.Mutex
	haltRun context.CancelCauseFunc // ends Run; guarded by haltMu
}

// initOperations constructs owners without starting observation IO.
func (a *App) initOperations() error {
	ops := a.config.Operations.WithDefaults()
	observed := ops.Observation != nil && ops.Observation.Enabled
	if observed {
		if err := ops.Validate(); err != nil {
			return err
		}
		if a.config.Database.Driver != config.DriverPostgres || a.config.Database.Postgres.MaxConns != 4 {
			return fmt.Errorf("operations.observation requires PostgreSQL max_conns=4")
		}
	}
	if ops.Enabled() {
		options := []opsguard.Option{opsguard.WithLogger(a.logger.Named("capacity"))}
		if observed {
			options = append(options, opsguard.WithObservationStats())
		}
		m, err := opsguard.NewMonitor(ops, a.ops.halt, options...)
		if err != nil {
			return fmt.Errorf("operations: %w", err)
		}
		a.ops.monitor, a.ops.rawObserver = m, m.ObserveRaw
	}
	if observed {
		var sampler *opsguard.StatsSampler
		own := a.ops.monitor == nil
		if own {
			sampler = opsguard.NewObservationStatsSampler()
		} else {
			sampler = a.ops.monitor.StatsSampler()
		}
		r, err := observation.New(*ops.Observation, sampler, own, observation.Options{Logger: a.logger.Named("observation")})
		if err != nil {
			if own {
				sampler.Close()
			}
			return err
		}
		a.ops.observation, a.ops.owned = r, true
	}
	return nil
}

// borrow lets a chain's App report to the root's owners, which it never
// starts or stops, and attaches the chain's store st to them.
func (o *operations) borrow(root *operations, st storage.Storage) error {
	o.rawObserver, o.observation = root.rawObserver, root.observation
	return o.attachStats(st, root.monitor)
}

// observeRaw passes raw window usage to the capacity monitor, if any.
func (o *operations) observeRaw(u window.Usage) {
	if o.rawObserver != nil {
		o.rawObserver(u)
	}
}

// attachStats lets the observation runtime, or else m, sample the statistics
// of st, if it is PostgreSQL, until close.
func (o *operations) attachStats(st storage.Storage, m *opsguard.Monitor) error {
	if o.statsDetach != nil {
		return nil
	}
	if s, ok := postgresStats(st); ok {
		if o.observation != nil {
			var err error
			o.statsDetach, err = o.observation.AttachStats(s)
			return err
		}
		if m != nil {
			o.statsDetach = m.AttachPostgresStats(s)
		}
	}
	return nil
}

// start runs the owned observation runtime and the monitor until ctx ends;
// the returned group is done when both have stopped.
func (o *operations) start(ctx context.Context, log *zap.Logger) *sync.WaitGroup {
	var running sync.WaitGroup
	if o.owned && o.observation != nil {
		running.Go(func() {
			if err := o.observation.Run(ctx); err != nil {
				log.Warn("Observation worker unavailable; indexing authority is unchanged")
			}
		})
	}
	if o.monitor != nil {
		running.Go(func() { _ = o.monitor.Run(ctx) })
	}
	return &running
}

// opened reports whether there is anything to close.
func (o *operations) opened() bool {
	return o.statsDetach != nil || o.owned || o.monitor != nil
}

// close runs before the store closes.
func (o *operations) close(log *zap.Logger) {
	if o.statsDetach != nil {
		o.statsDetach()
	}
	if o.owned {
		o.observation.Stop()
	}
	if o.monitor == nil {
		return
	}
	if err := o.monitor.Close(); err != nil {
		log.Warn("Failed to close the capacity journal", zap.Error(err))
	}
}

// haltWith registers the cancel function that ends Run.
func (o *operations) haltWith(cancel context.CancelCauseFunc) {
	o.haltMu.Lock()
	defer o.haltMu.Unlock()
	o.haltRun = cancel
}

// halt ends Run with h as its result. The latch is already written.
func (o *operations) halt(h *opsguard.HaltError) {
	o.haltMu.Lock()
	cancel := o.haltRun
	o.haltMu.Unlock()
	if cancel != nil {
		cancel(h)
	}
}

// chainFailure is the multichain failure policy: a classified failure is
// not restarted automatically, and a capacity or storage failure, shared by
// every chain of the process, latches and stops the whole process.
func (a *App) chainFailure(chain string, err error) bool {
	reason, ok := opsguard.Classify(err)
	if !ok {
		return false
	}
	if reason.ProcessWide() {
		a.latchFailure(chain, err)
		a.ops.halt(&opsguard.HaltError{Reason: reason, Detail: fmt.Sprintf("chain %s: %v", chain, err)})
	}
	return true
}

// latchFailure records a process-wide failure in the halt latch, so that a
// restart waits for the resume check. Other errors are left to the caller.
func (a *App) latchFailure(chain string, err error) {
	reason, ok := opsguard.Classify(err)
	path := a.config.Operations.HaltFile
	if !ok || !reason.ProcessWide() || path == "" {
		return
	}
	l := opsguard.Latch{Reason: reason, Chain: chain, Detail: err.Error(), At: time.Now(), StopDatabase: opsguard.StopsDatabase(err)}
	if werr := opsguard.WriteLatch(path, l); werr != nil {
		a.logger.Error("Failed to write the halt latch", zap.String("path", path), zap.Error(werr))
	}
}

// ResumeCheck runs the operator's resume check (the resume-check command):
// it samples the resume conditions of operations.capacity and removes the
// halt latch if they hold. It never starts indexing.
func ResumeCheck(ctx context.Context, cfg *config.Config, log *zap.Logger) error {
	if cfg.Operations.HaltFile == "" {
		return fmt.Errorf("resume-check needs operations.halt_file")
	}
	report, err := opsguard.Resume(ctx, cfg.Operations, opsguard.ResumeOptions{})
	fields := []zap.Field{zap.String("latch", cfg.Operations.HaltFile), zap.Int64s("free_bytes", report.FreeBytes), zap.Bool("cleared", report.Cleared)}
	if report.Postgres != nil {
		fields = append(fields, zap.Int64("postgres_bytes", *report.Postgres))
	}
	if report.Latch != nil {
		fields = append(fields, zap.String("reason", string(report.Latch.Reason)), zap.String("source", string(report.Latch.Source)), zap.String("chain", report.Latch.Chain))
	}
	switch {
	case err != nil:
		log.Error("Resume check refused", append(fields, zap.Error(err))...)
		return err
	case report.Latch == nil:
		log.Info("No halt latch; nothing to resume", fields...)
	default:
		log.Info("Resume conditions hold; halt latch removed. Start the indexer normally.", fields...)
	}
	return nil
}
