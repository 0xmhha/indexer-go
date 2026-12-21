package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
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

// Branches of App.run, the mode a run serves.
const (
	branchMultiChain = "multichain"
	branchExecution  = "execution_feed"
	branchAPINode    = "api_node"
	branchManaged    = "managed_feed"
	branchIngest     = "ingest"
)

// runConditions are the App fields App.run chooses its branch by.
type runConditions struct {
	multichain, execution, relay, fetcher, managed bool
}

func (c runConditions) String() string {
	return fmt.Sprintf("multichain=%t execution=%t relay=%t fetcher=%t managed=%t",
		c.multichain, c.execution, c.relay, c.fetcher, c.managed)
}

// runPriority is every combination of the conditions and the branch App.run
// takes for it. The order of the branches is the mode priority: multichain,
// execution feed, API node (a change stream relay, or no fetcher), managed
// feed, then the fetcher's ingest loop.
var runPriority = []struct {
	when runConditions
	want string
}{
	{runConditions{false, false, false, false, false}, branchAPINode},
	{runConditions{false, false, false, false, true}, branchAPINode},
	{runConditions{false, false, false, true, false}, branchIngest},
	{runConditions{false, false, false, true, true}, branchManaged},
	{runConditions{false, false, true, false, false}, branchAPINode},
	{runConditions{false, false, true, false, true}, branchAPINode},
	{runConditions{false, false, true, true, false}, branchAPINode},
	{runConditions{false, false, true, true, true}, branchAPINode},
	{runConditions{false, true, false, false, false}, branchExecution},
	{runConditions{false, true, false, false, true}, branchExecution},
	{runConditions{false, true, false, true, false}, branchExecution},
	{runConditions{false, true, false, true, true}, branchExecution},
	{runConditions{false, true, true, false, false}, branchExecution},
	{runConditions{false, true, true, false, true}, branchExecution},
	{runConditions{false, true, true, true, false}, branchExecution},
	{runConditions{false, true, true, true, true}, branchExecution},
	{runConditions{true, false, false, false, false}, branchMultiChain},
	{runConditions{true, false, false, false, true}, branchMultiChain},
	{runConditions{true, false, false, true, false}, branchMultiChain},
	{runConditions{true, false, false, true, true}, branchMultiChain},
	{runConditions{true, false, true, false, false}, branchMultiChain},
	{runConditions{true, false, true, false, true}, branchMultiChain},
	{runConditions{true, false, true, true, false}, branchMultiChain},
	{runConditions{true, false, true, true, true}, branchMultiChain},
	{runConditions{true, true, false, false, false}, branchMultiChain},
	{runConditions{true, true, false, false, true}, branchMultiChain},
	{runConditions{true, true, false, true, false}, branchMultiChain},
	{runConditions{true, true, false, true, true}, branchMultiChain},
	{runConditions{true, true, true, false, false}, branchMultiChain},
	{runConditions{true, true, true, false, true}, branchMultiChain},
	{runConditions{true, true, true, true, false}, branchMultiChain},
	{runConditions{true, true, true, true, true}, branchMultiChain},
}

// relayBusProbe is a change stream that counts the relay's reads.
type relayBusProbe struct{ consumes atomic.Int32 }

func (b *relayBusProbe) Join(context.Context, string, stream.Start) (uint64, error) { return 0, nil }

func (b *relayBusProbe) Consume(ctx context.Context, _ string, _ stream.Handler) error {
	b.consumes.Add(1)
	<-ctx.Done()
	return ctx.Err()
}

// Errors and messages by which each branch shows it ran.
var errExecutionRan = errors.New("execution feed ran")

const (
	msgMultiChainRan = "Starting multi-chain manager"
	msgAPINodeRan    = "Serving the API"
	errManagedRan    = "feed: application run is single-use"
	errIngestRan     = "--gap-recovery reads whole blocks"
)

// runProbes are the stand-ins of one priority case.
type runProbes struct {
	execution *executionServiceProbe
	bus       *relayBusProbe
	logs      *observer.ObservedLogs
}

// priorityApp builds an App whose fields meet c. Every stand-in shows by an
// error or a log message that its branch ran, and returns at once under a
// canceled context: the managed feed is already stopped, and the fetcher's
// ingest loop refuses gap recovery in declared mode before it reads.
func priorityApp(t *testing.T, c runConditions) (*App, runProbes) {
	t.Helper()
	core, logs := observer.New(zap.InfoLevel)
	log := zap.New(core)
	cfg := config.NewConfig()
	cfg.Indexer.Mode = config.ModeDeclared
	a := &App{config: cfg, logger: log, enableGapMode: true}
	p := runProbes{execution: &executionServiceProbe{err: errExecutionRan}, bus: &relayBusProbe{}, logs: logs}
	if c.multichain {
		m, err := multichain.NewManager(multichain.DefaultManagerConfig(), nil, log)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, m.Stop(context.Background())) })
		a.multichain = &multiChainSupervisor{manager: m}
	}
	if c.execution {
		a.executionFeed = p.execution
	}
	if c.relay {
		setRelay(a, stream.NewRelay(p.bus, "priority", func(events.Event) bool { return true }, log))
	}
	if c.fetcher {
		a.fetcher = fetch.NewFetcher(nil, nil, &fetch.Config{NoOutbox: true}, log, nil)
	}
	if c.managed {
		a.managedFeed = &managedFeed{stopped: true}
	}
	return a, p
}

// setRelay gives a the change stream relay of an API process.
func setRelay(a *App, r *stream.Relay) { a.apiNode = newAPINodeRuntime(r, a.logger) }

// ranBranches returns the branches whose marks a run left.
func ranBranches(p runProbes, err error) []string {
	var ran []string
	if p.logs.FilterMessage(msgMultiChainRan).Len() > 0 {
		ran = append(ran, branchMultiChain)
	}
	if p.execution.runs.Load() > 0 {
		ran = append(ran, branchExecution)
	}
	if p.logs.FilterMessage(msgAPINodeRan).Len() > 0 {
		ran = append(ran, branchAPINode)
	}
	if err != nil && strings.Contains(err.Error(), errManagedRan) {
		ran = append(ran, branchManaged)
	}
	if err != nil && strings.Contains(err.Error(), errIngestRan) {
		ran = append(ran, branchIngest)
	}
	return ran
}

// TestRunRolePriority pins which branch App.run takes for every combination
// of the fields it looks at. Swapping two branches gives a process another
// role (an indexing process serving only the API, or the reverse).
func TestRunRolePriority(t *testing.T) {
	require.Len(t, runPriority, 32, "every combination of five conditions")
	seen := map[runConditions]bool{}
	for _, tc := range runPriority {
		require.False(t, seen[tc.when], "%v listed twice", tc.when)
		seen[tc.when] = true
		t.Run(tc.when.String(), func(t *testing.T) {
			a, p := priorityApp(t, tc.when)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			err := a.run(ctx)
			require.Equal(t, []string{tc.want}, ranBranches(p, err), "run returned %v", err)
			switch tc.want {
			case branchMultiChain, branchAPINode:
				require.ErrorIs(t, err, context.Canceled)
			case branchExecution:
				require.ErrorIs(t, err, errExecutionRan)
				require.Equal(t, int32(1), p.execution.runs.Load())
			}
			relayRuns := int32(0)
			if tc.want == branchAPINode && tc.when.relay {
				relayRuns = 1
			}
			require.Equal(t, relayRuns, p.bus.consumes.Load(), "the relay runs only in an API node that has one")
		})
	}
}
