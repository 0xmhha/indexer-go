package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/testchain"
	"github.com/0xmhha/indexer-go/x/arc"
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

// TestTokenBalancesUSDCViewOnArc: on Arc the ERC-20 USDC contract lists the
// native balance at 6 decimals, after native sends that only the system
// emitter logs, ERC-20 transfers and gas; the emitter is not listed, and the
// transfer list keeps the ERC-20 transfer.
func TestTokenBalancesUSDCViewOnArc(t *testing.T) {
	usdc := common.HexToAddress("0x3600000000000000000000000000000000000000")
	a, b, c, d := testchain.NewAccount(0), testchain.NewAccount(1), testchain.NewAccount(2), testchain.NewAccount(3)
	ether := big.NewInt(1_000_000_000_000_000_000)
	unit := big.NewInt(1_000_000_000_000) // one 6-decimal unit in wei
	ch := testchain.NewChain(5042002, map[common.Address]*big.Int{
		a.Address: new(big.Int).Mul(ether, big.NewInt(1000)),
		b.Address: new(big.Int).Mul(ether, big.NewInt(1)),
	})
	// Metadata the node answers; its decimals are not the ones used.
	code, err := hex.DecodeString("608006fdde036395d89b4163313ce567" + "63a9059cbb6370a08231" + "6318160ddd")
	require.NoError(t, err)
	abiString := func(s string) []byte {
		out := append(common.BigToHash(big.NewInt(32)).Bytes(), common.BigToHash(big.NewInt(int64(len(s)))).Bytes()...)
		return append(out, common.RightPadBytes([]byte(s), 32)...)
	}
	ch.SetCode(usdc, code)
	ch.SetContract(usdc, testchain.ContractMock{
		"06fdde03": abiString("Node Name"),
		"95d89b41": abiString("NODE"),
		"313ce567": common.BigToHash(big.NewInt(18)).Bytes(),
	})
	transfer := func(contract, from, to common.Address, amount *big.Int) *types.Log {
		return &types.Log{Address: contract, Data: common.BigToHash(amount).Bytes(),
			Topics: []common.Hash{testchain.SigTransfer, common.BytesToHash(from.Bytes()), common.BytesToHash(to.Bytes())}}
	}
	price := big.NewInt(2_000_000_000)
	send := func(from testchain.Account, to common.Address, value *big.Int, logs ...*types.Log) testchain.TxSpec {
		return testchain.TxSpec{From: from, Tx: &types.LegacyTx{To: &to, Value: value, Gas: 100000, GasPrice: price}, Logs: logs}
	}

	// 1: a native send, logged by the emitter only.
	sent := new(big.Int).Add(ether, big.NewInt(123_456_789))
	ch.AddBlock(send(a, b.Address, sent, transfer(arc.NativeEmitter, a.Address, b.Address, sent)))
	// 2: an ERC-20 transfer, logged by both at their own decimals.
	five := big.NewInt(5_000_000)
	ch.AddBlock(send(a, usdc, new(big.Int),
		transfer(arc.NativeEmitter, a.Address, c.Address, new(big.Int).Mul(five, unit)),
		transfer(usdc, a.Address, c.Address, five)))
	// 3: gas without any log, and dust below one unit.
	dust := big.NewInt(500_000_000_000)
	ch.AddBlock(
		send(b, c.Address, new(big.Int)),
		send(a, d.Address, dust, transfer(arc.NativeEmitter, a.Address, d.Address, dust)),
	)
	base := indexWithGraphQL(t, ch, "")

	for name, account := range map[string]testchain.Account{"sender": a, "receiver": b, "erc20 recipient": c, "dust": d} {
		balance, tokens := balancesOf(t, base, account.Address)
		native, ok := new(big.Int).SetString(balance, 10)
		require.True(t, ok, balance)
		require.Positive(t, native.Sign(), name)
		require.NotContains(t, tokens, arc.NativeEmitter, name)
		want := new(big.Int).Quo(native, unit)
		if name == "dust" {
			require.Zero(t, want.Sign(), balance)
			require.NotContains(t, tokens, usdc, name)
			continue
		}
		require.Equal(t, want.String(), tokens[usdc], "%s: native balance %s", name, balance)
	}

	// The entry keeps the known decimals and takes its names from the node.
	// The transfer lists keep the ERC-20 transfer and not the emitter's logs.
	body, err := json.Marshal(map[string]string{"query": `{
		tokenBalances(address: "` + c.Address.Hex() + `") { address name symbol tokenType decimals }
		usdc: erc20TransfersByToken(token: "` + usdc.Hex() + `") { nodes { from to value } }
		emitter: erc20TransfersByToken(token: "` + arc.NativeEmitter.Hex() + `") { nodes { value } } }`})
	require.NoError(t, err)
	resp, err := http.Post(base+"/graphql", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	type transfers struct {
		Nodes []struct {
			From, To common.Address
			Value    string
		}
	}
	var out struct {
		Data struct {
			TokenBalances []struct {
				Address                 common.Address
				Name, Symbol, TokenType string
				Decimals                int
			}
			Usdc, Emitter transfers
		}
		Errors []any
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.Empty(t, out.Errors)
	require.Len(t, out.Data.TokenBalances, 1)
	entry := out.Data.TokenBalances[0]
	require.Equal(t, usdc, entry.Address)
	require.Equal(t, "Node Name", entry.Name)
	require.Equal(t, "NODE", entry.Symbol)
	require.Equal(t, "ERC20", entry.TokenType)
	require.Equal(t, 6, entry.Decimals)
	require.Len(t, out.Data.Usdc.Nodes, 1)
	require.Equal(t, a.Address, out.Data.Usdc.Nodes[0].From)
	require.Equal(t, c.Address, out.Data.Usdc.Nodes[0].To)
	require.Equal(t, five.String(), out.Data.Usdc.Nodes[0].Value)
	require.Empty(t, out.Data.Emitter.Nodes)
}
