package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/0xmhha/indexer-go/internal/client"
	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/feedtelemetry"
	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmstate"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmtrace"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feed"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	registry "github.com/0xmhha/indexer-go/pkg/projection"
	sourcerpc "github.com/0xmhha/indexer-go/pkg/source/rpc"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/window"
	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"
)

// feedWindowBindingKey records, in the capture database, which raw window
// storage a managed feed was first started with.
const feedWindowBindingKey = "app/feed-window/v1"

// factsFetcherBuilder builds a projection fetcher over captured facts and
// returns it with the capture generation it reads.
type factsFetcherBuilder func(ctx context.Context, st *capture.Store, p feed.Program, consumer string) (*fetch.Fetcher, uint64, error)

// managedFeedAssembler assembles the managed feed (source.feed) of one
// single-chain App: it opens the feed program, checks it against the node,
// prepares the capture store and the raw window, builds the first
// projection fetcher and the feed's optional tasks. It holds the App values
// the assembly reads; the App keeps the assembled managedFeed.
type managedFeedAssembler struct {
	config     *config.Config
	feed       feed.Config
	logger     *zap.Logger
	client     *client.Client
	profile    chains.Profile
	profileSrc *sourcerpc.Source
	profileErr error
	storage    storage.Storage
	observeRaw func(window.Usage)
	// buildFetcher builds the first fetcher and, after a capture reset,
	// its replacements.
	buildFetcher factsFetcherBuilder
}

// newManagedFeedAssembler returns the assembler of the App's managed feed.
// The App must have its client, chain profile and storage.
func (a *App) newManagedFeedAssembler() *managedFeedAssembler {
	return &managedFeedAssembler{
		config:       a.config,
		feed:         *a.config.Source.Feed,
		logger:       a.logger,
		client:       a.client,
		profile:      a.profile,
		profileSrc:   a.profileSrc,
		profileErr:   a.profileErr,
		storage:      a.storage,
		observeRaw:   a.ops.observeRaw,
		buildFetcher: a.buildFactsFetcher,
	}
}

// initManagedFeed assembles the managed feed and makes its first fetcher
// the App's fetcher.
func (a *App) initManagedFeed(ctx context.Context) error {
	m, err := a.newManagedFeedAssembler().assemble(ctx)
	if err != nil {
		return err
	}
	a.managedFeed, a.fetcher = m, m.first
	return nil
}

// assemble runs the assembly steps in order. A step that fails releases
// what the steps before it started: the first fetcher, then the telemetry.
func (s *managedFeedAssembler) assemble(ctx context.Context) (*managedFeed, error) {
	p, err := s.openProgram(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkNode(ctx, p); err != nil {
		return nil, err
	}
	db, ok := s.storage.(port.CaptureDatabase)
	if !ok {
		return nil, fmt.Errorf("feed requires capture database")
	}
	st, err := s.openCapture(ctx, db, p)
	if err != nil {
		return nil, err
	}
	stateDescriptor, required, err := stateStreamDescriptors(s.feed.StateProofs, p.Anchor)
	if err != nil {
		return nil, err
	}
	if err := bindStateStream(ctx, st, stateDescriptor, required); err != nil {
		return nil, err
	}
	if err := s.prepareWindow(ctx, db, st, p); err != nil {
		return nil, err
	}

	m := s.newManagedFeed(st, p, db, required)
	if err := s.buildFirst(ctx, m, st, p); err != nil {
		return nil, err
	}
	assembled := false
	if s.feed.Telemetry != nil {
		if err := s.attachTelemetry(m, p); err != nil {
			return nil, err
		}
		defer func() {
			if !assembled {
				m.releaseTelemetry()
				m.telemetry.Close()
			}
		}()
	}
	if err := s.configureProjection(ctx, m, st, p, stateDescriptor); err != nil {
		m.first.Close()
		return nil, err
	}
	if err := s.addProjectionTasks(m, st, p); err != nil {
		m.first.Close()
		return nil, err
	}
	m.projection = m.project
	assembled = true
	return m, nil
}

// openProgram opens the feed module's program.
func (s *managedFeedAssembler) openProgram(ctx context.Context) (feed.Program, error) {
	return feed.Open(ctx, s.feed, s.profileSrc)
}

// checkNode refuses a node whose chain or profile is not the feed's.
func (s *managedFeedAssembler) checkNode(ctx context.Context, p feed.Program) error {
	if s.profileErr != nil {
		return s.profileErr
	}
	actualID, e := s.client.GetChainID(ctx)
	if e != nil {
		return e
	}
	if actualID.String() != p.Chain.ID {
		return fmt.Errorf("feed chain identity differs from RPC chain id")
	}
	if s.profile.ID() != p.Profile.ID() {
		return fmt.Errorf("feed module and selected chain profile differ")
	}
	return nil
}

// openCapture opens the capture store, refuses a changed finality
// authority and initializes the store for the program's plan and anchor.
func (s *managedFeedAssembler) openCapture(ctx context.Context, db port.CaptureDatabase, p feed.Program) (*capture.Store, error) {
	st, err := capture.New(db, p.Chain, s.profileSrc)
	if err != nil {
		return nil, err
	}
	// Reject authority changes before Open can finish a previously durable GC.
	old, e := st.State(ctx)
	if e != nil && !errors.Is(e, port.ErrNotFound) {
		return nil, e
	}
	policy := finalityPolicyID(p.Policy)
	if e == nil && finalityConflict(old, policy) {
		return nil, capture.ErrConflict
	}
	if err := st.Initialize(ctx, p.Plan, p.Anchor, nil); err != nil {
		return nil, err
	}
	// Bind and check the tracked-state deletion contract BEFORE raw Open can
	// resume a durable deletion. The GC session uses the same pure verifier.
	return st.WithSupplementVerifier(evmstate.Verifier(p.Profile)), nil
}

// finalityPolicyID is the id of a finality policy, empty without one.
func finalityPolicyID(policy capture.FinalityPolicy) string {
	if policy == nil {
		return ""
	}
	return policy.ID()
}

// finalityConflict reports whether a stored capture state was finalized
// under another authority than policy.
func finalityConflict(old capture.State, policy string) bool {
	return (old.FinalityPolicy != "" && old.FinalityPolicy != policy) || (old.FinalityPolicy == "" && old.Finalized != nil && policy != "")
}

// stateStreamDescriptors returns the state proof stream of the feed
// (nil without one) and, when the stream is required, the same descriptor.
func stateStreamDescriptors(c *evmstate.Config, anchor model.FeedBlock) (stream, required *model.SupplementStreamDescriptor, err error) {
	if c == nil {
		return nil, nil, nil
	}
	d, err := c.Descriptor(anchor)
	if err != nil {
		return nil, nil, err
	}
	stream = &d
	if d.Required {
		required = &d
	}
	return stream, required, nil
}

// bindStateStream binds the required supplement (none when required is
// nil) and initializes the state proof stream.
func bindStateStream(ctx context.Context, st *capture.Store, stream, required *model.SupplementStreamDescriptor) error {
	if err := st.BindRequiredSupplement(ctx, required); err != nil {
		return err
	}
	if stream != nil {
		if _, err := st.InitializeSupplementStream(ctx, *stream); err != nil {
			return err
		}
	}
	return nil
}

// prepareWindow checks the recorded window binding, initializes the volume
// and creates the window on a first start, checks the window opens and
// records the binding.
func (s *managedFeedAssembler) prepareWindow(ctx context.Context, db port.CaptureDatabase, st *capture.Store, p feed.Program) error {
	opts, err := s.config.WindowStorage.OptionsFor(s.feed.Window, p.Chain)
	if err != nil {
		return err
	}
	binding := windowBinding(opts)
	ready, err := windowBound(ctx, db, p.Chain, binding)
	if err != nil {
		return err
	}
	if err := s.openWindow(ctx, st, opts, ready); err != nil {
		return err
	}
	// This durable binding makes repeated first-start flags safe for manager/
	// process restarts. Once recorded, missing storage is ALWAYS an Open error.
	return recordWindowBinding(ctx, db, p.Chain, binding)
}

// windowBinding is the recorded identity of the raw window storage.
func windowBinding(opts window.Options) []byte {
	binding, _ := json.Marshal(struct{ Volume, Root, Path, Reservation string }{opts.Volume.ID, opts.Volume.Root, opts.Path, opts.Reservation})
	return binding
}

// windowBound reports whether binding is already recorded; a different
// recorded binding is a conflict.
func windowBound(ctx context.Context, db port.CaptureDatabase, chain model.FeedChain, binding []byte) (bool, error) {
	ready := false
	err := db.CaptureView(ctx, chain, func(r port.CaptureReader) error {
		old, e := r.Get([]byte(feedWindowBindingKey))
		if errors.Is(e, port.ErrNotFound) {
			return nil
		}
		if e != nil {
			return e
		}
		if !bytes.Equal(old, binding) {
			return capture.ErrConflict
		}
		ready = true
		return nil
	})
	return ready, err
}

// openWindow initializes the volume and creates the window when the
// binding is not recorded yet and the feed asks for it, otherwise opens the
// existing window; either way the window is closed again.
func (s *managedFeedAssembler) openWindow(ctx context.Context, st *capture.Store, opts window.Options, ready bool) error {
	if s.feed.InitializeVolume && !ready {
		if err := window.InitializeVolume(opts.Volume); err != nil {
			return err
		}
	}
	var raw *window.Store
	var err error
	if s.feed.CreateWindow && !ready {
		state, e := st.State(ctx)
		if e != nil {
			return e
		}
		if state.Sequence != 0 || state.PendingDelete != (common.Hash{}) {
			return capture.ErrConflict
		}
		raw, err = window.Create(opts)
	} else {
		raw, err = st.OpenWindow(ctx, opts)
	}
	if err != nil {
		return err
	}
	return raw.Close()
}

// recordWindowBinding records binding unless the same one is recorded.
func recordWindowBinding(ctx context.Context, db port.CaptureDatabase, chain model.FeedChain, binding []byte) error {
	return db.CaptureUpdate(ctx, chain, func(w port.CaptureWriter) error {
		old, e := w.Get([]byte(feedWindowBindingKey))
		if e == nil {
			if !bytes.Equal(old, binding) {
				return capture.ErrConflict
			}
			return nil
		}
		if !errors.Is(e, port.ErrNotFound) {
			return e
		}
		return w.Put([]byte(feedWindowBindingKey), binding)
	})
}

// newManagedFeed returns the managed feed with its capture session; the
// fetcher, telemetry and tasks are added by the later steps.
func (s *managedFeedAssembler) newManagedFeed(st *capture.Store, p feed.Program, db port.CaptureDatabase, required *model.SupplementStreamDescriptor) *managedFeed {
	m := &managedFeed{store: st, program: p, db: db, storage: s.storage, log: s.logger, signal: &registry.Signal{}, session: capture.SessionConfig{Storage: s.config.WindowStorage, Instance: s.feed.Window, Plan: p.Plan, Anchor: p.Anchor, Logger: s.logger, OnUsage: s.observeRaw}}
	m.session.RequiredSupplement, m.session.SupplementVerifier = required, evmstate.Verifier(p.Profile)
	m.session.OnCommit = m.signal.Notify
	return m
}

// buildFirst sets the feed's fetcher builder and builds the first fetcher.
func (s *managedFeedAssembler) buildFirst(ctx context.Context, m *managedFeed, st *capture.Store, p feed.Program) error {
	build, consumer := s.buildFetcher, s.feed.Consumer
	m.build = func(ctx context.Context) (*fetch.Fetcher, uint64, error) {
		return build(ctx, st, p, consumer)
	}
	var err error
	m.first, m.firstEpoch, err = m.build(ctx)
	return err
}

// attachTelemetry creates the feed telemetry and attaches it to the RPC
// pool. On failure it releases the telemetry and closes the first fetcher.
func (s *managedFeedAssembler) attachTelemetry(m *managedFeed, p feed.Program) error {
	var err error
	m.telemetry, err = feedtelemetry.New(p.Anchor, p.Plan, s.feed.Telemetry.ReceiveIntervalTarget)
	if err != nil {
		m.first.Close()
		return err
	}
	m.releaseTelemetry, err = s.client.Pool().AttachTelemetry(m.telemetry)
	if err != nil {
		m.telemetry.Close()
		m.first.Close()
		return err
	}
	return nil
}

// projectionDescriptor returns the projection descriptor of the program
// and its workers, before the optional streams are added.
func projectionDescriptor(p feed.Program, workers []string, telemetry *feedtelemetry.Recorder) model.ProjectionDescriptor {
	descriptor := model.ProjectionDescriptor{Version: 1, Anchor: p.Anchor, Plan: p.Plan, Workers: append([]string{}, workers...)}
	blobs := p.BlobCapability
	descriptor.BlobCapability = &blobs
	for _, name := range workers {
		if name == model.SourceSearchWorker {
			descriptor.SourceSearch = &model.SourceSearchDescriptor{Version: 1, Profile: p.Profile.ID()}
		}
		if name == model.SourceLookupWorker {
			descriptor.SourceLookup = &model.SourceLookupDescriptor{Version: 1, Profile: p.Profile.ID()}
		}
	}
	descriptor.Telemetry = telemetry.Descriptor()
	return descriptor
}

// configureProjection adds the state proof and call trace tasks and
// records the projection descriptor through the first fetcher. The caller
// closes the first fetcher when it fails.
func (s *managedFeedAssembler) configureProjection(ctx context.Context, m *managedFeed, st *capture.Store, p feed.Program, stateDescriptor *model.SupplementStreamDescriptor) error {
	descriptor := projectionDescriptor(p, s.feed.Projections, m.telemetry)
	if stateDescriptor != nil {
		if err := s.addStateTasks(ctx, m, st, p, *stateDescriptor, &descriptor); err != nil {
			return err
		}
	}
	if s.feed.CallTraces != nil {
		if err := s.addCallTraceTask(ctx, m, st, p, &descriptor); err != nil {
			return err
		}
	}
	return m.first.ConfigureProjection(ctx, descriptor)
}

// addStateTasks adds the state proof supplier and, when the feed projects
// state changes, the state projection.
func (s *managedFeedAssembler) addStateTasks(ctx context.Context, m *managedFeed, st *capture.Store, p feed.Program, d model.SupplementStreamDescriptor, descriptor *model.ProjectionDescriptor) error {
	c := s.feed.StateProofs
	supplier, err := evmstate.New(st, p.Profile, s.client.RPCClient())
	if err != nil {
		return err
	}
	m.stateSupplier = supplier
	descriptor.StateProofs = &d
	m.extraTasks = append(m.extraTasks, func(ctx context.Context) error { return supplier.Run(ctx, d, c.PollInterval) })
	if !c.ProjectChanges {
		return nil
	}
	changes := evmstate.ProjectionDescriptor(d)
	if _, err := st.InitializeStateProjection(ctx, changes); err != nil {
		return err
	}
	descriptor.StateChanges = &changes
	m.extraTasks = append(m.extraTasks, func(ctx context.Context) error {
		return evmstate.RunProjection(ctx, st, p.Profile, changes, c.PollInterval)
	})
	return nil
}

// addCallTraceTask initializes the call trace stream and adds its
// supplier.
func (s *managedFeedAssembler) addCallTraceTask(ctx context.Context, m *managedFeed, st *capture.Store, p feed.Program, descriptor *model.ProjectionDescriptor) error {
	c := s.feed.CallTraces
	d, err := c.Descriptor(p.Anchor, p.Profile.ID())
	if err != nil {
		return err
	}
	if _, err := st.InitializeSupplementStream(ctx, d); err != nil {
		return err
	}
	supplier, err := evmtrace.New(st, p.Profile, s.client.RPCClient())
	if err != nil {
		return err
	}
	descriptor.CallTraces = &d
	m.extraTasks = append(m.extraTasks, func(ctx context.Context) error { return supplier.Run(ctx, d, c.PollInterval) })
	return nil
}

// addProjectionTasks adds one task per independent projection worker.
func (s *managedFeedAssembler) addProjectionTasks(m *managedFeed, st *capture.Store, p feed.Program) error {
	projections, err := newProjectionRegistry()
	if err != nil {
		return err
	}
	tasks, err := projectionTasks(projections, s.feed.Projections, projectionDeps{store: st, profile: p.Profile, fresh: s.profileSrc}, m.signal)
	if err != nil {
		return err
	}
	m.extraTasks = append(m.extraTasks, tasks...)
	return nil
}
