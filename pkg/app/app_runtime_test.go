package app

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/multichain"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	"github.com/0xmhha/indexer-go/pkg/stream"
)

// emptyManager returns a multichain manager without chains, stopped when
// the test ends.
func emptyManager(t *testing.T, log *zap.Logger) *multichain.Manager {
	t.Helper()
	m, err := multichain.NewManager(multichain.DefaultManagerConfig(), nil, log)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, m.Stop(context.Background())) })
	return m
}

// declaredGapFetcher is a fetcher whose ingest loop, in declared mode with
// gap recovery, returns before it reads anything.
func declaredGapFetcher(log *zap.Logger) (*fetch.Fetcher, *config.Config) {
	cfg := config.NewConfig()
	cfg.Indexer.Mode = config.ModeDeclared
	return fetch.NewFetcher(nil, nil, &fetch.Config{NoOutbox: true}, log, nil), cfg
}

// TestRuntimesWithoutApp builds each runtime from its constructor, with no
// App, and runs it.
func TestRuntimesWithoutApp(t *testing.T) {
	t.Run("multichain", func(t *testing.T) {
		core, logs := observer.New(zap.InfoLevel)
		log := zap.New(core)
		m := emptyManager(t, log)
		r := newMultiChainRuntime(m, log)
		require.Same(t, m, r.manager)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, r.Run(ctx), context.Canceled)
		require.Equal(t, 1, logs.FilterMessage(msgMultiChainRan).Len())
	})
	t.Run("api node without relay", func(t *testing.T) {
		core, logs := observer.New(zap.InfoLevel)
		r := newAPINodeRuntime(nil, zap.New(core))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, r.Run(ctx), context.Canceled)
		require.Equal(t, 1, logs.FilterMessage(msgAPINodeRan).Len())
	})
	t.Run("api node with relay", func(t *testing.T) {
		bus := &relayBusProbe{}
		relay := stream.NewRelay(bus, "runtime", func(events.Event) bool { return true }, zap.NewNop())
		r := newAPINodeRuntime(relay, zap.NewNop())
		require.Same(t, relay, r.relay)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		require.ErrorIs(t, r.Run(ctx), context.Canceled)
		require.Equal(t, int32(1), bus.consumes.Load())
	})
	t.Run("ingest", func(t *testing.T) {
		log := zap.NewNop()
		f, cfg := declaredGapFetcher(log)
		r := newIngestRuntime(f, cfg, log, true)
		require.Same(t, f, r.fetcher)
		require.ErrorContains(t, r.Run(t.Context()), errIngestRan)
	})
}

// TestSelectRuntimeReturnsTheModesService: the execution feed, the managed
// feed and an API node's runtime run as they are; the App wraps nothing
// around them.
func TestSelectRuntimeReturnsTheModesService(t *testing.T) {
	log := zap.NewNop()
	exec := &executionServiceProbe{}
	a := &App{config: config.NewConfig(), logger: log, executionFeed: exec}
	require.Same(t, exec, a.selectRuntime())

	managed := &managedFeed{stopped: true}
	a = &App{config: config.NewConfig(), logger: log, managedFeed: managed}
	a.fetcher, _ = declaredGapFetcher(log)
	require.Same(t, managed, a.selectRuntime())

	node := newAPINodeRuntime(nil, log)
	a = &App{config: config.NewConfig(), logger: log, apiNode: node}
	require.Same(t, node, a.selectRuntime())
}

// TestRuntimeStopSemantics: Stop of the runtimes App.run adds does nothing,
// as no stop of their work existed before them: it may come before Run,
// twice, and during Run, and Run still ends only with its context. The
// release steps (stepMultichain, stepFetcher) still stop the manager and
// the fetcher. The execution and managed feeds keep their own Stop.
func TestRuntimeStopSemantics(t *testing.T) {
	log := zap.NewNop()
	f, cfg := declaredGapFetcher(log)
	runtimes := map[string]func(t *testing.T) appRuntime{
		"multichain": func(t *testing.T) appRuntime { return newMultiChainRuntime(emptyManager(t, log), log) },
		"api node": func(*testing.T) appRuntime {
			relay := stream.NewRelay(&relayBusProbe{}, "stop", func(events.Event) bool { return true }, log)
			return newAPINodeRuntime(relay, log)
		},
		"api node without relay": func(*testing.T) appRuntime { return newAPINodeRuntime(nil, log) },
	}
	for name, build := range runtimes {
		t.Run(name, func(t *testing.T) {
			r := build(t)
			r.Stop() // before Run
			r.Stop() // twice

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- r.Run(ctx) }()
			var stops sync.WaitGroup
			for range 4 {
				stops.Go(r.Stop) // during Run
			}
			stops.Wait()
			select {
			case err := <-done:
				t.Fatalf("Stop ended Run: %v", err)
			default:
			}
			cancel()
			require.ErrorIs(t, <-done, context.Canceled)
			r.Stop() // after Run
		})
	}
	t.Run("ingest", func(t *testing.T) {
		r := newIngestRuntime(f, cfg, log, true)
		r.Stop()
		r.Stop()
		done := make(chan error, 1)
		go func() { done <- r.Run(t.Context()) }()
		r.Stop()
		require.ErrorContains(t, <-done, errIngestRan)
		r.Stop()
	})
}
