package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// nativeEmitterProfileID is a test profile that names the scenario's ERC-20
// as its native coin contract without defining it as a token.
const nativeEmitterProfileID = "native-emitter-test"

var registerNativeEmitterProfile = sync.OnceFunc(func() {
	never := func(chains.NodeInfo) bool { return false }
	chains.Register(evm.New(nativeEmitterProfileID, evm.WithDetect(never),
		evm.WithNativeCoinContract(testchain.BuildDefault().ERC20)), -1)
})

// indexWithGraphQL indexes chain under the profile adapter names (empty:
// detected) and serves GraphQL at the returned base URL.
func indexWithGraphQL(t *testing.T, chain *testchain.Chain, adapter string) string {
	t.Helper()
	srv := testchain.NewServer(chain)
	t.Cleanup(srv.Close)
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
	cfg.API.Enabled = true
	cfg.API.Host = "127.0.0.1"
	cfg.API.Port = freeAPIPort(t)
	cfg.API.EnableGraphQL = true
	cfg.API.EnableJSONRPC = false
	cfg.API.EnableWebSocket = false
	enableTestChainFeatures(cfg)
	app, err := NewApp(cfg, zap.NewNop(), false, adapter)
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, chain.Head()))
	return fmt.Sprintf("http://127.0.0.1:%d", cfg.API.Port)
}

// balancesOf asks the API for addr's native balance and token balances,
// keyed by token contract.
func balancesOf(t *testing.T, base string, addr common.Address) (string, map[common.Address]string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"query": `{ addressBalance(address: "` + addr.Hex() + `")
		tokenBalances(address: "` + addr.Hex() + `") { address balance } }`})
	require.NoError(t, err)
	resp, err := http.Post(base+"/graphql", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Data struct {
			AddressBalance string `json:"addressBalance"`
			TokenBalances  []struct {
				Address common.Address `json:"address"`
				Balance string         `json:"balance"`
			} `json:"tokenBalances"`
		} `json:"data"`
		Errors []any `json:"errors"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.Empty(t, out.Errors)
	tokens := map[common.Address]string{}
	for _, token := range out.Data.TokenBalances {
		tokens[token.Address] = token.Balance
	}
	return out.Data.AddressBalance, tokens
}

// TestTokenBalancesNativeCoinEqualsAddressBalance: on StableNet the native
// coin's entry of tokenBalances is the address's native balance, after gas,
// fee income and genesis allocations that its Transfer logs do not show.
func TestTokenBalancesNativeCoinEqualsAddressBalance(t *testing.T) {
	sc := testchain.BuildStableNet()
	base := indexWithGraphQL(t, sc.Chain, "")
	listed := 0
	for _, addr := range sc.Chain.Accounts() {
		balance, tokens := balancesOf(t, base, addr)
		want, ok := new(big.Int).SetString(balance, 10)
		require.True(t, ok, balance)
		got, found := tokens[testchain.NativeCoinAdapterAddress]
		if want.Sign() == 0 {
			require.False(t, found, "%s holds no native coin", addr.Hex())
			continue
		}
		require.True(t, found, "%s holds %s", addr.Hex(), want)
		require.Equal(t, balance, got, addr.Hex())
		listed++
	}
	require.NotZero(t, listed)
}

// TestTokenBalancesLeaveOutANativeCoinThatIsNoToken: a native coin contract
// the chain does not define as a token is not listed, whatever its Transfer
// logs add up to.
func TestTokenBalancesLeaveOutANativeCoinThatIsNoToken(t *testing.T) {
	registerNativeEmitterProfile()
	sc := testchain.BuildDefault()
	base := indexWithGraphQL(t, sc.Chain, nativeEmitterProfileID)
	for _, addr := range sc.Chain.Accounts() {
		_, tokens := balancesOf(t, base, addr)
		require.NotContains(t, tokens, sc.ERC20, addr.Hex())
	}
}
