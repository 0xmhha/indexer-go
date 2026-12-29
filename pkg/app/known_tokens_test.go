package app

import (
	"context"
	"errors"
	"maps"
	"math/big"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// knownTokenProfile is a test profile that defines the metadata of token
// contracts on the test chain's id (chains.KnownTokenProfile). It never
// accepts a node by detection; configurations select it by id.
type knownTokenProfile struct {
	*evm.Profile
	tokens map[common.Address]chains.KnownToken
}

// KnownTokens returns the profile's tokens on the test chain and none on
// any other chain.
func (p knownTokenProfile) KnownTokens(chainID uint64) map[common.Address]chains.KnownToken {
	if chainID != testchain.DefaultChainID {
		return nil
	}
	return maps.Clone(p.tokens)
}

// DefinesKnownTokens overrides the embedded evm.Profile's answer, as
// chains.KnownTokensDefiner asks of a profile that overrides KnownTokens.
func (p knownTokenProfile) DefinesKnownTokens() bool { return len(p.tokens) > 0 }

// Profile ids of the two test profiles and the metadata each defines for
// the default scenario's ERC-20 contract.
const (
	knownTokenAlpha = "known-token-alpha"
	knownTokenBeta  = "known-token-beta"
)

var knownTokenDefinitions = map[string]chains.KnownToken{
	knownTokenAlpha: {Name: "Alpha Coin", Symbol: "ALPHA", Decimals: 6},
	knownTokenBeta:  {Name: "Beta Coin", Symbol: "BETA", Decimals: 8},
}

// registerKnownTokenProfiles registers the two test profiles once per test
// binary: both define the same contract with different metadata.
var registerKnownTokenProfiles = sync.OnceFunc(func() {
	contract := testchain.BuildDefault().ERC20
	never := func(chains.NodeInfo) bool { return false }
	for id, t := range knownTokenDefinitions {
		chains.Register(knownTokenProfile{
			Profile: evm.New(id, evm.WithDetect(never)),
			tokens:  map[common.Address]chains.KnownToken{contract: t},
		}, -1)
	}
})

// TestMultiChainKnownTokensStayWithTheirChain: two chains whose profiles
// define different metadata for the same token contract each describe the
// token with their own profile's definition.
func TestMultiChainKnownTokensStayWithTheirChain(t *testing.T) {
	registerKnownTokenProfiles()
	sc := testchain.BuildDefault()
	servers := map[string]*testchain.Server{}
	for _, id := range []string{knownTokenAlpha, knownTokenBeta} {
		srv := testchain.NewServer(testchain.BuildDefault().Chain)
		t.Cleanup(srv.Close)
		servers[id] = srv
	}

	root := filepath.Join(t.TempDir(), "db")
	alpha, beta := chainEntry("alpha", servers[knownTokenAlpha].URL()), chainEntry("beta", servers[knownTokenBeta].URL())
	alpha.AdapterType, beta.AdapterType = knownTokenAlpha, knownTokenBeta
	cfg := multiChainConfig(t, root, alpha, beta)
	cfg.API.Enabled = false
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- app.Run(runCtx) }()
	defer func() {
		stop()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("run: %v", err)
		}
		app.Shutdown()
	}()

	head := sc.Chain.Head()
	chainProfiles := map[string]string{"alpha": knownTokenAlpha, "beta": knownTokenBeta}
	for id := range chainProfiles {
		require.Eventually(t, func() bool {
			ci, err := app.multichain.manager.GetChain(id)
			if err != nil {
				return false
			}
			h, ok := ci.IndexedHeight(ctx)
			return ok && h == head
		}, time.Minute, 20*time.Millisecond, "chain %s indexed to its head", id)
	}

	holder := sc.Accounts[1].Address
	for id, profile := range chainProfiles {
		store, _, ok := app.multichain.manager.ChainStore(id)
		require.True(t, ok)
		balances, err := store.GetTokenBalances(ctx, holder, "")
		require.NoError(t, err)
		var got *port.TokenBalance
		for i := range balances {
			if balances[i].ContractAddress == sc.ERC20 {
				got = &balances[i]
			}
		}
		require.NotNil(t, got, "chain %s: balance of %s", id, sc.ERC20.Hex())
		want := knownTokenDefinitions[profile]
		assert.Equal(t, want.Name, got.Name, "chain %s name", id)
		assert.Equal(t, want.Symbol, got.Symbol, "chain %s symbol", id)
		if assert.NotNil(t, got.Decimals, "chain %s decimals", id) {
			assert.Equal(t, want.Decimals, *got.Decimals, "chain %s decimals", id)
		}
	}
}

// storeWithoutKnownTokens is a store that cannot take known tokens: the
// embedded interface hides any SetKnownTokens of the value inside.
type storeWithoutKnownTokens struct{ storage.Storage }

// storeTakingKnownTokens records what the setters gave it.
type storeTakingKnownTokens struct {
	storage.Storage
	got    map[common.Address]chains.KnownToken
	native common.Address
}

func (s *storeTakingKnownTokens) SetNativeCoinContract(contract common.Address) { s.native = contract }

func (s *storeTakingKnownTokens) SetKnownTokens(known map[common.Address]chains.KnownToken) {
	s.got = known
}

// TestInjectKnownTokens: a profile's definitions reach a store that takes
// them; a profile that defines tokens refuses to start on a chain id over 64
// bits or with a store that cannot take them, instead of losing them; a
// profile that defines none starts as before.
func TestInjectKnownTokens(t *testing.T) {
	stablenet, ok := chains.Lookup("stablenet")
	require.True(t, ok)
	generic, ok := chains.Lookup(evm.ID)
	require.True(t, ok)
	over64 := new(big.Int).Lsh(big.NewInt(1), 64)
	id := big.NewInt(8283)

	taking := &storeTakingKnownTokens{}
	require.NoError(t, injectKnownTokens(taking, stablenet, id))
	require.Equal(t, chains.KnownTokensOf(stablenet, 8283), taking.got)
	require.NotEmpty(t, taking.got)

	require.ErrorContains(t, injectKnownTokens(&storeTakingKnownTokens{}, stablenet, over64), "does not fit")
	require.ErrorContains(t, injectKnownTokens(storeWithoutKnownTokens{}, stablenet, id), "cannot take")

	for _, chainID := range []*big.Int{id, over64} {
		require.NoError(t, injectKnownTokens(storeWithoutKnownTokens{}, generic, chainID), "chain %s", chainID)
	}
}

// TestInjectKnownTokensRefusesViewDecimals: a token that shows the native
// balance has at most as many decimals as the balance, so startup refuses
// others and names the contract.
func TestInjectKnownTokensRefusesViewDecimals(t *testing.T) {
	contract := common.Address{0x36}
	inject := func(token chains.KnownToken) error {
		profile := knownTokenProfile{Profile: evm.New("view-decimals-test"),
			tokens: map[common.Address]chains.KnownToken{contract: token}}
		return injectKnownTokens(&storeTakingKnownTokens{}, profile, big.NewInt(testchain.DefaultChainID))
	}
	for _, decimals := range []int{-1, 19} {
		require.ErrorContains(t, inject(chains.KnownToken{Decimals: decimals, NativeView: true}), contract.Hex(), "%d decimals", decimals)
	}
	for _, decimals := range []int{0, 6, 18} {
		require.NoError(t, inject(chains.KnownToken{Decimals: decimals, NativeView: true}), "%d decimals", decimals)
	}
	require.NoError(t, inject(chains.KnownToken{Decimals: 24}), "another token keeps its decimals")
}

// TestInjectNativeCoin: the native coin contract reaches a store that takes
// it; a store that cannot take it stops the startup of a chain that has one.
func TestInjectNativeCoin(t *testing.T) {
	stablenet, ok := chains.Lookup("stablenet")
	require.True(t, ok)
	generic, ok := chains.Lookup(evm.ID)
	require.True(t, ok)

	taking := &storeTakingKnownTokens{}
	require.NoError(t, injectNativeCoin(taking, stablenet))
	require.Equal(t, testchain.NativeCoinAdapterAddress, taking.native)
	require.ErrorContains(t, injectNativeCoin(storeWithoutKnownTokens{}, stablenet), "cannot take")
	require.NoError(t, injectNativeCoin(storeWithoutKnownTokens{}, generic))
}
