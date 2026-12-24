package app

import (
	"context"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// blobChain is a chain whose blob transactions cover the ways a gas payer
// appears in a block: several transactions, a failed one, an account first
// funded in the same block, one recorded in an earlier block, and ordinary
// blocks after them.
type blobChain struct {
	chain   *testchain.Chain
	a, b, c testchain.Account
	d       testchain.Account
	noPrice bool
}

var blobGasPriceWei = big.NewInt(2_000_000_000)

func newBlobChain(noPrice bool) *blobChain {
	bc := &blobChain{
		a: testchain.NewAccount(1), b: testchain.NewAccount(2),
		c: testchain.NewAccount(3), d: testchain.NewAccount(4), noPrice: noPrice,
	}
	funds := new(big.Int).Exp(big.NewInt(10), big.NewInt(20), nil)
	bc.chain = testchain.NewChain(testchain.DefaultChainID, map[common.Address]*big.Int{
		bc.a.Address: funds, bc.c.Address: funds,
	})
	bc.chain.AddBlock(
		bc.blob(bc.a, bc.b.Address, 1000, 2),
		bc.transfer(bc.a, bc.b.Address, 7),
		failed(bc.blob(bc.c, bc.b.Address, 5, 1)),
	)
	bc.chain.AddBlock(
		bc.transfer(bc.a, bc.d.Address, 1_000_000_000_000_000_000),
		bc.blob(bc.d, bc.b.Address, 9, 1),
		bc.blob(bc.d, bc.b.Address, 0, 1),
	)
	bc.chain.AddBlock(bc.blob(bc.a, bc.b.Address, 3, 1))
	bc.chain.AddBlock(bc.transfer(bc.a, bc.b.Address, 11), bc.transfer(bc.c, bc.b.Address, 13))
	return bc
}

func (bc *blobChain) transfer(from testchain.Account, to common.Address, value int64) testchain.TxSpec {
	return testchain.TxSpec{From: from, Tx: &types.LegacyTx{To: &to, Value: big.NewInt(value), Gas: 21000, GasPrice: blobGasPriceWei}}
}

func (bc *blobChain) blob(from testchain.Account, to common.Address, value int64, blobs int) testchain.TxSpec {
	hashes := make([]common.Hash, blobs)
	for i := range hashes {
		hashes[i] = common.Hash{0x01, byte(i + 1)} // versioned hash
	}
	return testchain.TxSpec{From: from, NoBlobGasPrice: bc.noPrice, Tx: &types.BlobTx{
		To: to, Value: uint256.NewInt(uint64(value)), Gas: 21000,
		GasTipCap: uint256.NewInt(1_000_000_000), GasFeeCap: uint256.NewInt(2_000_000_000),
		BlobFeeCap: uint256.NewInt(testchain.BlobGasPrice), BlobHashes: hashes,
	}}
}

func failed(s testchain.TxSpec) testchain.TxSpec {
	s.Failed = true
	return s
}

// requireUnpricedBlobReceipt makes sure the run stored the first blob receipt
// without a price, so that the test exercises the intended path.
func requireUnpricedBlobReceipt(t *testing.T, app *App, bc *blobChain) {
	t.Helper()
	r, err := app.storage.GetReceipt(context.Background(), bc.chain.Block(1).Block.Transactions()[0].Hash())
	require.NoError(t, err)
	require.NotZero(t, r.BlobGasUsed)
	require.Nil(t, r.BlobGasPrice)
}

// TestNativeBalancesWithUnpricedBlobGas reads the chain from era1 archives,
// which carry no blob gas price: the payer of a blob transaction must still
// end every block with the chain's balance.
func TestNativeBalancesWithUnpricedBlobGas(t *testing.T) {
	bc := newBlobChain(false)
	srv := testchain.NewServer(bc.chain)
	defer srv.Close()
	head := bc.chain.Head()
	eraDir := t.TempDir()
	require.NoError(t, bc.chain.WriteEra1(filepath.Join(eraDir, "test-00000-00000000.era1"), 0, head))

	app, err := NewApp(eraConfig(t, srv.URL(), eraDir, filepath.Join(t.TempDir(), "db")), zap.NewNop(), false, "")
	require.NoError(t, err)
	defer app.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	require.NoError(t, app.fetcher.FetchRange(ctx, 0, head))

	requireUnpricedBlobReceipt(t, app, bc)
	requireChainBalances(t, app, bc.chain)
}

// TestNativeBalancesWithUnpricedBlobGasPaths covers the other ways a block
// reaches balance.native: prepared outside the writer, backfilled from stored
// blocks, and indexed again after a reorganization.
func TestNativeBalancesWithUnpricedBlobGasPaths(t *testing.T) {
	t.Run("state prefetch", func(t *testing.T) {
		bc := newBlobChain(true)
		srv := testchain.NewServer(bc.chain)
		defer srv.Close()
		cfg := config.NewConfig()
		cfg.RPC.Endpoint = srv.URL()
		cfg.RPC.Timeout = 5 * time.Second
		setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
		cfg.API.Enabled = false
		cfg.Indexer.StatePrefetch = true
		enableTestChainFeatures(cfg)
		app, err := NewApp(cfg, zap.NewNop(), false, "")
		require.NoError(t, err)
		defer app.Shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		require.NoError(t, app.fetcher.FetchRange(ctx, 0, bc.chain.Head()))
		requireUnpricedBlobReceipt(t, app, bc)
		requireChainBalances(t, app, bc.chain)
	})
	t.Run("backfill", func(t *testing.T) {
		bc := newBlobChain(true)
		srv := testchain.NewServer(bc.chain)
		defer srv.Close()
		dir := filepath.Join(t.TempDir(), "db")
		head := bc.chain.Head()
		indexWithFeatures(t, srv, dir, 0, head, map[string]bool{"balance.native": false})
		app, err := startAppFeatures(t, srv, dir, nil) // backfills 0..head
		require.NoError(t, err)
		defer app.Shutdown()
		requireChainBalances(t, app, bc.chain)
	})
	t.Run("reorg", func(t *testing.T) {
		bc := newBlobChain(true)
		srv := testchain.NewServer(bc.chain)
		defer srv.Close()
		head := bc.chain.Head()
		dir := filepath.Join(t.TempDir(), "db")
		runSession(t, srv, dir, 0, head)

		bc.chain.Reorg(1)
		bc.chain.AddBlockWithExtra([]byte("fork"), bc.blob(bc.c, bc.b.Address, 21, 2))
		bc.chain.AddBlockWithExtra([]byte("fork"), bc.transfer(bc.a, bc.c.Address, 23))
		bc.chain.AddBlockWithExtra([]byte("fork"), bc.blob(bc.a, bc.c.Address, 25, 1))
		bc.chain.AddBlockWithExtra([]byte("fork"))

		app := startApp(t, srv, dir) // recovery rolls back to block 1
		defer app.Shutdown()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		latest, err := app.storage.GetLatestHeight(ctx)
		require.NoError(t, err)
		require.Equal(t, uint64(1), latest, "rolled back to the fork point")
		require.NoError(t, app.fetcher.FetchRange(ctx, latest+1, bc.chain.Head()))
		requireChainBalances(t, app, bc.chain)
	})
}
