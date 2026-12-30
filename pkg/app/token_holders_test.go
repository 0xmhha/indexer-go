package app

import (
	"context"
	"math/big"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

const (
	holdersFeature = "token.holders"
	// afterHoldersName names a test feature that runs after token.holders.
	afterHoldersName = "test.fail_after_holders"
)

// failAfterHolders makes afterHolders fail block 2 while it is set.
var failAfterHolders atomic.Bool

type afterHolders struct{}

func (afterHolders) Name() string       { return afterHoldersName }
func (afterHolders) Requires() []string { return []string{holdersFeature} }
func (afterHolders) Register(r feature.Registrar) error {
	r.OnBlock(feature.BlockHandlerFunc(func(_ context.Context, b *feature.Block) error {
		if b.Model.Number == 2 && failAfterHolders.Load() {
			return errFeatureFailed
		}
		return nil
	}))
	return nil
}

func init() { feature.Register(afterHolders{}) }

var (
	holderToken = common.HexToAddress("0x0000000000000000000000000000000000007001")
	holderNFT   = common.HexToAddress("0x0000000000000000000000000000000000007002")
	holderA     = common.HexToAddress("0x00000000000000000000000000000000000000a1")
	holderB     = common.HexToAddress("0x00000000000000000000000000000000000000b2")
	holderC     = common.HexToAddress("0x00000000000000000000000000000000000000c3")
	holderD     = common.HexToAddress("0x00000000000000000000000000000000000000d4")
)

// holdersChain moves a token between four accounts over three blocks: a
// mint, a self transfer, a holder that reaches zero and comes back, a zero
// amount, a burn, an overdraft (a balance with no Transfer event behind it)
// and an ERC-721 transfer, which is no balance.
type holdersChain struct {
	chain *testchain.Chain
	from  testchain.Account
}

func newHoldersChain() *holdersChain {
	from := testchain.NewAccount(1)
	h := &holdersChain{from: from, chain: testchain.NewChain(testchain.DefaultChainID,
		map[common.Address]*big.Int{from.Address: new(big.Int).Lsh(big.NewInt(1), 80)})}
	zero := common.Address{}
	h.addBlock(transferLog(holderToken, zero, holderA, 100), transferLog(holderToken, holderA, holderB, 30), transferLog(holderToken, holderA, holderA, 10))
	h.addBlock(transferLog(holderToken, holderB, holderC, 30), transferLog(holderToken, holderC, holderB, 30), transferLog(holderToken, holderA, holderD, 0))
	h.addBlock(transferLog(holderToken, holderA, zero, 10), transferLog(holderToken, holderD, holderA, 5), nftLog(zero, holderC, 1))
	return h
}

// addBlock adds a block with one transaction per log.
func (h *holdersChain) addBlock(logs ...*types.Log) {
	specs := make([]testchain.TxSpec, 0, len(logs))
	for _, l := range logs {
		specs = append(specs, testchain.TxSpec{From: h.from, GasUsed: 60000, Logs: []*types.Log{l},
			Tx: &types.LegacyTx{To: &l.Address, Gas: 100000, GasPrice: big.NewInt(2_000_000_000)}})
	}
	h.chain.AddBlock(specs...)
}

func transferLog(token, from, to common.Address, value int64) *types.Log {
	return &types.Log{Address: token, Data: common.BigToHash(big.NewInt(value)).Bytes(), Topics: []common.Hash{
		common.HexToHash(port.ERC20TransferTopic), common.BytesToHash(from.Bytes()), common.BytesToHash(to.Bytes())}}
}

func nftLog(from, to common.Address, id int64) *types.Log {
	return &types.Log{Address: holderNFT, Topics: []common.Hash{common.HexToHash(port.ERC20TransferTopic),
		common.BytesToHash(from.Bytes()), common.BytesToHash(to.Bytes()), common.BigToHash(big.NewInt(id))}}
}

func startHoldersApp(t *testing.T, srv *testchain.Server, dir string, on bool) *App {
	t.Helper()
	app, err := startAppFeatures(t, srv, dir, map[string]bool{holdersFeature: on})
	require.NoError(t, err)
	return app
}

func holdersQuery(t *testing.T, app *App, query string) map[string]interface{} {
	t.Helper()
	h, err := graphql.NewHandler(app.storage, zap.NewNop())
	require.NoError(t, err)
	res := h.ExecuteQuery(query, map[string]interface{}{"t": holderToken.Hex(), "a": holderA.Hex()})
	require.Empty(t, res.Errors)
	return res.Data.(map[string]interface{})
}

const holderQueries = `query($t: String!, $a: String!) {
	tokenHolders(token: $t) { nodes { holderAddress balance lastUpdatedBlock } totalCount }
	tokenHolderCount(token: $t)
	tokenBalance(token: $t, holder: $a)
	tokenHolderStats(token: $t) { holderCount transferCount lastActivityBlock }
}`

// TestTokenHolders: with token.holders on, the holder queries answer from
// the block's ERC-20 transfers; off, they answer as before the feature.
func TestTokenHolders(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hc := newHoldersChain()
	srv := testchain.NewServer(hc.chain)
	defer srv.Close()

	app := startHoldersApp(t, srv, filepath.Join(t.TempDir(), "on"), true)
	defer app.Shutdown()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, hc.chain.Head()))
	row := func(h common.Address, balance, block string) map[string]interface{} {
		return map[string]interface{}{"holderAddress": h.Hex(), "balance": balance, "lastUpdatedBlock": block}
	}
	assert.Equal(t, map[string]interface{}{
		"tokenHolders": map[string]interface{}{
			"nodes":      []interface{}{row(holderA, "65", "3"), row(holderB, "30", "2")},
			"totalCount": 2,
		},
		"tokenHolderCount": 2,
		"tokenBalance":     "65",
		"tokenHolderStats": map[string]interface{}{"holderCount": 2, "transferCount": 8, "lastActivityBlock": "3"},
	}, holdersQuery(t, app, holderQueries))
	reader := app.storage.(port.TokenHolderIndexReader)
	held, _, err := reader.GetHolderTokens(ctx, holderB, port.Page{})
	require.NoError(t, err)
	require.Len(t, held, 1, "the ERC-721 transfer is no balance")
	assert.Equal(t, holderToken, held[0].TokenAddress)
	held, _, err = reader.GetHolderTokens(ctx, holderC, port.Page{})
	require.NoError(t, err)
	assert.Empty(t, held)

	off := startHoldersApp(t, srv, filepath.Join(t.TempDir(), "off"), false)
	defer off.Shutdown()
	require.NoError(t, off.fetcher.FetchRange(ctx, 0, hc.chain.Head()))
	assert.Equal(t, map[string]interface{}{
		"tokenHolders":     map[string]interface{}{"nodes": []interface{}{}, "totalCount": 0},
		"tokenHolderCount": 0,
		"tokenBalance":     "0",
		"tokenHolderStats": nil,
	}, holdersQuery(t, off, holderQueries))
}

// TestTokenHoldersEnabledLate: enabling the feature on an indexed database
// backfills it offline, in order, to the storage of indexing with it on.
func TestTokenHoldersEnabledLate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hc := newHoldersChain()
	srv := testchain.NewServer(hc.chain)
	defer srv.Close()
	index := func(dir string, on bool) {
		app := startHoldersApp(t, srv, dir, on)
		require.NoError(t, app.fetcher.FetchRange(ctx, 0, hc.chain.Head()))
		app.Shutdown()
	}
	reference := filepath.Join(t.TempDir(), "reference")
	index(reference, true)
	late := filepath.Join(t.TempDir(), "late")
	index(late, false)
	startHoldersApp(t, srv, late, true).Shutdown() // the backfill runs at startup
	assert.Empty(t, testchain.SummarizeDiff(testchain.DiffKeyspace(dumpDir(t, reference), dumpDir(t, late), 20)))
}

// TestTokenHoldersReorg: a reorganization restores balances, holder counts
// and transfer counts, so the storage is that of indexing the new chain.
func TestTokenHoldersReorg(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hc := newHoldersChain()
	srv := testchain.NewServer(hc.chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	app := startHoldersApp(t, srv, dir, true)
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, hc.chain.Head()))

	hc.chain.Reorg(1)
	hc.addBlock(transferLog(holderToken, holderA, holderC, 60), transferLog(holderToken, holderB, holderD, 1))
	hc.addBlock(transferLog(holderToken, holderC, holderA, 2))
	hc.addBlock(transferLog(holderToken, common.Address{}, holderD, 7))
	newHead := hc.chain.Head()

	loopCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- app.fetcher.Run(loopCtx) }()
	require.Eventually(t, func() bool {
		b, err := app.storage.GetBlock(ctx, newHead)
		return err == nil && b.Hash == hc.chain.Block(newHead).Block.Hash()
	}, time.Minute, 20*time.Millisecond, "the new branch is indexed")
	stop()
	<-done
	count, _ := app.fetcher.Reorgs()
	require.EqualValues(t, 1, count)
	app.Shutdown()

	fresh := filepath.Join(t.TempDir(), "fresh")
	freshApp := startHoldersApp(t, srv, fresh, true)
	require.NoError(t, freshApp.fetcher.FetchRange(ctx, 0, newHead))
	stats, err := freshApp.storage.(port.TokenHolderIndexReader).GetTokenHolderStats(ctx, holderToken)
	require.NoError(t, err)
	assert.Equal(t, port.TokenHolderStats{TokenAddress: holderToken, HolderCount: 4, TransferCount: 7, LastActivityAt: 4}, *stats)
	freshApp.Shutdown()
	assert.Empty(t, testchain.SummarizeDiff(testchain.DiffKeyspace(dumpDir(t, fresh), dumpDir(t, dir), 20)))
}

// TestTokenHoldersFailedBlock: a block that fails after token.holders ran
// keeps nothing of it, so indexing the block again counts it once.
func TestTokenHoldersFailedBlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hc := newHoldersChain()
	srv := testchain.NewServer(hc.chain)
	defer srv.Close()
	start := func(dir string) *App {
		app, err := startAppFeatures(t, srv, dir, map[string]bool{holdersFeature: true, afterHoldersName: true})
		require.NoError(t, err)
		return app
	}
	reference := filepath.Join(t.TempDir(), "reference")
	app := start(reference)
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, hc.chain.Head()))
	app.Shutdown()

	retried := filepath.Join(t.TempDir(), "retried")
	app = start(retried)
	failAfterHolders.Store(true)
	defer failAfterHolders.Store(false)
	require.ErrorIs(t, app.fetcher.FetchRange(ctx, 0, hc.chain.Head()), errFeatureFailed)
	failAfterHolders.Store(false)
	require.NoError(t, app.fetcher.FetchRange(ctx, 2, hc.chain.Head()))
	app.Shutdown()
	assert.Empty(t, testchain.SummarizeDiff(testchain.DiffKeyspace(dumpDir(t, reference), dumpDir(t, retried), 20)))
}

// TestTokenHoldersStorageError: a block whose holder update fails is not
// committed.
func TestTokenHoldersStorageError(t *testing.T) {
	pebbleOnly(t) // writes an unreadable record
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hc := newHoldersChain()
	srv := testchain.NewServer(hc.chain)
	defer srv.Close()
	app := startHoldersApp(t, srv, filepath.Join(t.TempDir(), "db"), true)
	defer app.Shutdown()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, 1))
	require.NoError(t, app.storage.(port.KV).Put(ctx, []byte("/data/token/holderstats/"+holderToken.Hex()), []byte("{")))

	require.ErrorContains(t, app.fetcher.FetchRange(ctx, 2, hc.chain.Head()), "holders of")
	latest, err := app.storage.GetLatestHeight(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, latest)
}
