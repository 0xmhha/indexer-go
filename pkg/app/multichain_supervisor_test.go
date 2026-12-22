package app

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/multichain"
)

// childCall is one call of a fake chain App factory.
type childCall struct {
	cfg     *config.Config
	adapter string
}

// fakeChildren is a chain App factory that records its calls and fails.
type fakeChildren struct {
	mu    sync.Mutex
	calls []childCall
	err   error
}

func (f *fakeChildren) newChild(cfg *config.Config, _ *zap.Logger, adapter string) (*App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, childCall{cfg: cfg, adapter: adapter})
	return nil, f.err
}

func (f *fakeChildren) snapshot() []childCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]childCall(nil), f.calls...)
}

// failures records the chains a failure policy was told about.
type failures struct {
	mu   sync.Mutex
	errs map[string]error
}

func (f *failures) policy(chain string, err error) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs[chain] = err
	return true
}

func (f *failures) snapshot() map[string]error {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]error, len(f.errs))
	for k, v := range f.errs {
		out[k] = v
	}
	return out
}

// TestMultiChainSupervisorWithoutApp: a supervisor built from the
// configuration, a logger, a chain App factory and a failure policy, with no
// App, creates the manager, starts each chain through the factory with the
// chain's configuration and profile, and reports a failed start to the
// policy.
func TestMultiChainSupervisorWithoutApp(t *testing.T) {
	cfg := mappingConfig()
	errChild := errors.New("fake child start failure")
	children := &fakeChildren{err: errChild}
	failed := &failures{errs: map[string]error{}}

	s := newMultiChainSupervisor(cfg, zap.NewNop(), children.newChild, failed.policy)
	require.NoError(t, s.initManager())
	require.NotNil(t, s.manager)
	managed := managedChains(t, cfg)
	require.Len(t, managed, 2)

	require.NoError(t, s.manager.Start(t.Context()))
	t.Cleanup(func() { require.NoError(t, s.manager.Stop(t.Context())) })

	calls := children.snapshot()
	require.Len(t, calls, 2)
	// The full entry names its profile; "auto" is detected from the node.
	wantAdapter := map[string]string{managed[0].ID: managed[0].AdapterType, managed[1].ID: ""}
	for i, call := range calls {
		cc := managed[i]
		require.Equal(t, s.chainAppConfig(&cc), call.cfg, "chain %s configuration", cc.ID)
		require.Equal(t, wantAdapter[cc.ID], call.adapter, "chain %s profile", cc.ID)
	}

	// The name reaches no chain App, so it is read from the manager itself.
	held := map[string]*multichain.ChainInfo{}
	for _, info := range s.manager.ListChains() {
		held[info.ID] = info
	}
	require.Len(t, held, 2)
	for _, cc := range managed {
		info := held[cc.ID]
		require.NotNil(t, info, "chain %s in the manager", cc.ID)
		require.Equal(t, []any{cc.Name, cc.ChainID, cc.RPCEndpoint, cc.WSEndpoint, cc.AdapterType, cc.StartHeight},
			[]any{info.Name, info.ChainID, info.RPCEndpoint, info.WSEndpoint, info.AdapterType, info.StartHeight}, "chain %s in the manager", cc.ID)
	}

	got := failed.snapshot()
	require.Len(t, got, 2)
	for _, cc := range managed {
		require.ErrorIs(t, got[cc.ID], errChild, "chain %s failure reaches the policy", cc.ID)
	}
}

// TestMultiChainSupervisorChainAppConfigWithoutApp: the chain configuration
// comes from the supervisor's configuration alone.
func TestMultiChainSupervisorChainAppConfigWithoutApp(t *testing.T) {
	cfg := mappingConfig()
	s := newMultiChainSupervisor(cfg, zap.NewNop(), nil, nil)
	entry := cfg.MultiChain.Chains[0]
	child := s.chainAppConfig(&entry)
	require.Equal(t, entry.RPCEndpoint, child.RPC.Endpoint)
	require.Equal(t, chainDatabase(cfg.Database, entry.ID), child.Database)
	require.False(t, child.API.Enabled)
	require.False(t, child.MultiChainMode())
	require.True(t, cfg.MultiChainMode(), "the shared configuration is not changed")
}

// TestMultiChainSupervisorManagerError: an invalid manager configuration
// leaves the supervisor without a manager.
func TestMultiChainSupervisorManagerError(t *testing.T) {
	cfg := mappingConfig()
	cfg.MultiChain.Chains[1].ID = cfg.MultiChain.Chains[0].ID
	s := newMultiChainSupervisor(cfg, zap.NewNop(), (&fakeChildren{}).newChild, nil)
	require.ErrorContains(t, s.initManager(), "failed to create multi-chain manager")
	require.Nil(t, s.manager)
}
