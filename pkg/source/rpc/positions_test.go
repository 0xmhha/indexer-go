package rpc_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	gethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/source/rpc"
	"github.com/0xmhha/indexer-go/pkg/testchain"
	"github.com/0xmhha/indexer-go/x/arc"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

const replacedTotal = "indexer_block_position_values_replaced_total"

var positionFields = []string{
	"receipt_block_number", "receipt_transaction_index",
	"log_block_number", "log_block_hash", "log_transaction_hash", "log_transaction_index", "log_index",
}

func replaced(t *testing.T) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	for _, f := range positionFields {
		out[f] = counter(t, replacedTotal, f)
	}
	return out
}

// requireCounted requires each of fields to have been counted n times since
// before, and every other field not at all.
func requireCounted(t *testing.T, before map[string]float64, n float64, fields ...string) {
	t.Helper()
	after := replaced(t)
	for _, f := range positionFields {
		want := before[f]
		for _, c := range fields {
			if c == f {
				want += n
			}
		}
		require.InDelta(t, want, after[f], 0, f)
	}
}

// position is where a receipt or one of its logs says it is.
type position struct {
	Block     uint64
	BlockHash common.Hash
	Tx        common.Hash
	TxIndex   uint
	LogIndex  uint
}

func positions(rs []*model.Receipt) []position {
	var out []position
	for _, r := range rs {
		out = append(out, position{Block: r.BlockNumber, BlockHash: r.BlockHash, Tx: r.TxHash, TxIndex: r.TxIndex})
		for _, l := range r.Logs {
			out = append(out, position{Block: l.BlockNumber, BlockHash: l.BlockHash, Tx: l.TxHash, TxIndex: l.TxIndex, LogIndex: l.Index})
		}
	}
	return out
}

// spacedChain has a block 2 whose first and last transactions emit two logs
// each, with a transaction without logs between them.
func spacedChain(t *testing.T) *testchain.Chain {
	t.Helper()
	a, to := testchain.NewAccount(1), testchain.NewAccount(2).Address
	chain := testchain.NewChain(testchain.DefaultChainID, map[common.Address]*big.Int{a.Address: new(big.Int).Lsh(big.NewInt(1), 80)})
	spec := func(logs int) testchain.TxSpec {
		s := testchain.TxSpec{From: a, Tx: &types.LegacyTx{To: &to, Gas: 100_000, GasPrice: big.NewInt(2_000_000_000)}, GasUsed: 50_000}
		for i := range logs {
			s.Logs = append(s.Logs, &types.Log{Address: to, Topics: []common.Hash{{byte(i + 1)}}})
		}
		return s
	}
	chain.AddBlock()
	chain.AddBlock(spec(2), spec(0), spec(2))
	return chain
}

// wantPositions are the positions of a block's receipts in the chain.
func wantPositions(chain *testchain.Chain, n uint64) []position {
	b := chain.Block(n)
	var out []position
	var index uint
	for i, tx := range b.Block.Transactions() {
		p := position{Block: n, BlockHash: b.Block.Hash(), Tx: tx.Hash(), TxIndex: uint(i)}
		out = append(out, p)
		for range b.Receipts[i].Logs {
			p.LogIndex = index
			index++
			out = append(out, p)
		}
	}
	return out
}

// The place of a receipt and of a log is taken from the verified block,
// whatever the node says, and a value that differed is counted once.
func TestPositionValuesComeFromTheVerifiedBlock(t *testing.T) {
	chain := spacedChain(t)
	block := chain.Block(2)
	txs := block.Block.Transactions()
	last := txs[2].Hash()
	huge := "0xffffffffffffffff"
	allOnes := common.MaxHash.Hex()

	// values are what the node says instead: wrong, the value another entry
	// or the parent block has, and the largest one. nil removes the field.
	fields := []struct {
		name, field, key       string
		wrong, duplicate, huge string
	}{
		{"receipt blockNumber", "receipt_block_number", "blockNumber", "0x3", "0x1", huge},
		{"receipt transactionIndex", "receipt_transaction_index", "transactionIndex", "0x1", "0x0", huge},
		{"log blockNumber", "log_block_number", "blockNumber", "0x3", "0x1", huge},
		{"log blockHash", "log_block_hash", "blockHash", common.Hash{1}.Hex(), block.Block.ParentHash().Hex(), allOnes},
		{"log transactionHash", "log_transaction_hash", "transactionHash", common.Hash{1}.Hex(), txs[0].Hash().Hex(), allOnes},
		{"log transactionIndex", "log_transaction_index", "transactionIndex", "0x1", "0x0", huge},
		{"log logIndex", "log_index", "logIndex", "0x9", "0x0", huge},
	}
	for _, path := range receiptPaths {
		for _, f := range fields {
			for kind, value := range map[string]any{"missing": nil, "wrong": f.wrong, "duplicate": f.duplicate, "huge": f.huge} {
				t.Run(path.name+"/"+f.name+"/"+kind, func(t *testing.T) {
					set := func(o object) {
						if value == nil {
							delete(o, f.key)
						} else {
							o[f.key] = value
						}
					}
					srv, proxy := tampered(t, chain)
					if path.disable != "" {
						srv.DisableMethod(path.disable)
					}
					proxy.SetAlter(editReceipt(t, last, func(r object) {
						if f.field == "receipt_block_number" || f.field == "receipt_transaction_index" {
							set(r)
							return
						}
						for _, l := range r["logs"].([]any) {
							set(l.(object))
						}
					}))
					src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test"))
					before := replaced(t)

					_, rs, err := src.BlockWithReceipts(context.Background(), 2)
					if kind == "missing" && f.field == "log_transaction_hash" {
						// The receipt decoder requires the field.
						require.ErrorContains(t, err, "transactionHash")
						requireCounted(t, before, 0)
						return
					}
					require.NoError(t, err)
					require.Equal(t, wantPositions(chain, 2), positions(rs))
					requireCounted(t, before, 1, f.field)
				})
			}
		}
	}
}

// moveLogs reports every log of tx one place later than it is.
func moveLogs(t *testing.T, tx common.Hash) testchain.Alter {
	return editReceipt(t, tx, func(r object) {
		for _, v := range r["logs"].([]any) {
			l := v.(object)
			l["logIndex"] = hexutil.EncodeUint64(hexutil.MustDecodeUint64(l["logIndex"].(string)) + 1)
		}
	})
}

// A block whose two roots were skipped is numbered from the block too, and
// every block that had a differing value counts.
func TestPositionValuesOfSkippedRoots(t *testing.T) {
	chain := spacedChain(t)
	txs := chain.Block(2).Block.Transactions()
	_, proxy := tampered(t, chain)
	proxy.SetAlter(both(setTxType(t, txs[1].Hash(), "0x77"), moveLogs(t, txs[2].Hash())))
	src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test"))
	before, unverified := replaced(t), counter(t, unverifiedTotal, "tx_root")

	for range 2 {
		_, rs, err := src.BlockWithReceipts(context.Background(), 2)
		require.NoError(t, err)
		require.Equal(t, wantPositions(chain, 2), positions(rs))
	}
	require.InDelta(t, unverified+2, counter(t, unverifiedTotal, "tx_root"), 0)
	requireCounted(t, before, 2, "log_index")
}

// Nothing is counted or logged for a block that is refused.
func TestRefusedBlockCountsNoPosition(t *testing.T) {
	chain := spacedChain(t)
	txs := chain.Block(2).Block.Transactions()
	_, proxy := tampered(t, chain)
	proxy.SetAlter(both(moveLogs(t, txs[0].Hash()), editReceipt(t, txs[2].Hash(), func(r object) {
		r["cumulativeGasUsed"] = "0xffffff"
	})))
	core, logs := observer.New(zap.DebugLevel)
	src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test"))
	src.SetLogger(zap.New(core))
	before := replaced(t)

	requireRefused(t, src, 2, chains.CommitmentGasUsed)
	requireCounted(t, before, 0)
	require.Zero(t, logs.Len())
}

// A profile that turns the check off keeps the node's positions.
func TestPositionValuesAreKeptWithoutTheCheck(t *testing.T) {
	chain := spacedChain(t)
	last := chain.Block(2).Block.Transactions()[2].Hash()
	for _, path := range receiptPaths {
		t.Run(path.name, func(t *testing.T) {
			srv, proxy := tampered(t, chain)
			if path.disable != "" {
				srv.DisableMethod(path.disable)
			}
			proxy.SetAlter(moveLogs(t, last))
			src := rpc.New(dial(t, proxy.URL()), evm.New("evm-off", evm.WithCommitmentCheck(false)))
			before := replaced(t)

			_, rs, err := src.BlockWithReceipts(context.Background(), 2)
			require.NoError(t, err)
			require.Equal(t, []uint{3, 4}, []uint{rs[2].Logs[0].Index, rs[2].Logs[1].Index})
			requireCounted(t, before, 0)
		})
	}
}

var checkSettings = map[string]bool{"checked": true, "not checked": false}

// A removed log says its block is not canonical: the read fails in every
// profile and the height is read again.
func TestRemovedLogIsRefused(t *testing.T) {
	chain := spacedChain(t)
	last := chain.Block(2).Block.Transactions()[2].Hash()
	for _, path := range receiptPaths {
		for name, check := range checkSettings {
			t.Run(path.name+"/"+name, func(t *testing.T) {
				srv, proxy := tampered(t, chain)
				if path.disable != "" {
					srv.DisableMethod(path.disable)
				}
				proxy.SetAlter(both(moveLogs(t, last),
					editReceipt(t, last, func(r object) {
						logs := r["logs"].([]any)
						require.Greater(t, len(logs), 1, "the removed log must not be the first")
						logs[len(logs)-1].(object)["removed"] = true
					})))
				src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test", evm.WithCommitmentCheck(check)))
				before := replaced(t)

				_, rs, err := src.BlockWithReceipts(context.Background(), 2)
				require.ErrorIs(t, err, rpc.ErrInconsistentReceipts)
				require.ErrorContains(t, err, "removed")
				require.Nil(t, rs)
				requireCounted(t, before, 0)

				proxy.SetAlter(nil)
				_, rs, err = src.BlockWithReceipts(context.Background(), 2)
				require.NoError(t, err)
				require.Equal(t, wantPositions(chain, 2), positions(rs))
			})
		}
	}
}

// A custom decoder that returns no receipt, or a receipt with a missing log,
// fails the read.
func TestNilReceiptOrLogFromDecoderIsRefused(t *testing.T) {
	chain := spacedChain(t)
	decoders := map[string]evm.ReceiptDecoder{
		"nil receipt": func(json.RawMessage) (*model.Receipt, error) { return nil, nil },
		"nil log": func(raw json.RawMessage) (*model.Receipt, error) {
			var r struct {
				TxHash    common.Hash `json:"transactionHash"`
				BlockHash common.Hash `json:"blockHash"`
			}
			err := json.Unmarshal(raw, &r)
			return &model.Receipt{TxHash: r.TxHash, BlockHash: r.BlockHash, Logs: []*model.Log{nil}}, err
		},
	}
	for _, path := range receiptPaths {
		for name, decoder := range decoders {
			for setting, check := range checkSettings {
				t.Run(path.name+"/"+name+"/"+setting, func(t *testing.T) {
					srv, proxy := tampered(t, chain)
					if path.disable != "" {
						srv.DisableMethod(path.disable)
					}
					src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test",
						evm.WithReceiptDecoder(decoder), evm.WithCommitmentCheck(check)))
					_, rs, err := src.BlockWithReceipts(context.Background(), 2)
					require.ErrorIs(t, err, rpc.ErrInconsistentReceipts)
					require.Nil(t, rs)
				})
			}
		}
	}
}

// Blocks read at once report each differing field once in the process.
func TestPositionWarningOnceConcurrently(t *testing.T) {
	rpc.ResetPositionWarnings()
	chain := spacedChain(t)
	block, receipts := recordedAnswers(t, chain, 2)
	last := chain.Block(2).Block.Transactions()[2].Hash()
	receipts = both(moveLogs(t, last), editReceipt(t, last, func(r object) { r["transactionIndex"] = "0x63" }))(
		"eth_getBlockReceipts", nil, receipts)
	core, logs := observer.New(zap.WarnLevel)
	// Two sources, as a process indexing two chains has, without sockets.
	sources := [2]*rpc.Source{}
	for i := range sources {
		sources[i] = rpc.New(inProcess(t, block, receipts), evm.New("evm-test"))
		sources[i].SetLogger(zap.New(core))
	}
	before := replaced(t)

	start := make(chan struct{})
	errs := make(chan error, 32)
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := sources[i%2].BlockWithReceipts(context.Background(), 2)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	var fields []any
	for _, entry := range logs.All() {
		fields = append(fields, entry.ContextMap()["field"])
	}
	require.ElementsMatch(t, []any{"receipt_transaction_index", "log_index"}, fields)
	requireCounted(t, before, 32, "receipt_transaction_index", "log_index")
}

// recordedNode answers the two calls of a block read with one recorded
// block, in process.
type recordedNode struct{ block, receipts json.RawMessage }

func (n recordedNode) GetBlockByNumber(string, bool) json.RawMessage { return n.block }
func (n recordedNode) GetBlockReceipts(string) json.RawMessage       { return n.receipts }

func inProcess(t *testing.T, block, receipts json.RawMessage) *gethrpc.Client {
	t.Helper()
	server := gethrpc.NewServer()
	t.Cleanup(server.Stop)
	require.NoError(t, server.RegisterName("eth", recordedNode{block, receipts}))
	c := gethrpc.DialInProc(server)
	t.Cleanup(c.Close)
	return c
}

// recordedAnswers returns what a server of chain answers for block n.
func recordedAnswers(t testing.TB, chain *testchain.Chain, n uint64) (block, receipts json.RawMessage) {
	t.Helper()
	srv := testchain.NewServer(chain)
	defer srv.Close()
	c, err := gethrpc.Dial(srv.URL())
	require.NoError(t, err)
	defer c.Close()
	require.NoError(t, c.Call(&block, "eth_getBlockByNumber", hexutil.EncodeUint64(n), true))
	require.NoError(t, c.Call(&receipts, "eth_getBlockReceipts", hexutil.EncodeUint64(n)))
	return block, receipts
}

// derived returns the positions evm.DeriveReceipts gives the block's
// receipts, as it does for blocks read from history archives.
func derived(t *testing.T, profile chains.Profile, b *model.Block, rs []*model.Receipt) []position {
	t.Helper()
	items := make([]rlp.RawValue, len(rs))
	for i, r := range rs {
		enc, err := chains.EncodeReceipt(r.Type, r)
		require.NoError(t, err)
		if r.Type != types.LegacyTxType {
			enc, err = rlp.EncodeToBytes(enc)
			require.NoError(t, err)
		}
		items[i] = enc
	}
	list, err := rlp.EncodeToBytes(items)
	require.NoError(t, err)
	out, err := profile.(chains.BinaryProfile).DeriveReceipts(b, list)
	require.NoError(t, err)
	return positions(out)
}

// Honest blocks keep the node's positions, which are the ones derived from
// the block for history archives.
func TestHonestPositionsEqualDerivedOnes(t *testing.T) {
	before := replaced(t)
	compared := 0
	compare := func(t *testing.T, profile chains.Profile, src *rpc.Source, n uint64) {
		b, rs, err := src.BlockWithReceipts(context.Background(), n)
		require.NoError(t, err, "block %d", n)
		if len(rs) > 0 {
			require.Equal(t, derived(t, profile, b, rs), positions(rs), "block %d", n)
			compared++
		}
	}
	scenarios := []struct {
		name    string
		chain   *testchain.Chain
		profile chains.Profile
	}{
		{"default", testchain.BuildDefault().Chain, evm.New("evm-test")},
		{"load", testchain.BuildLoad(8, 20, 200).Chain, evm.New("evm-test")},
		{"dex", testchain.BuildDEX().Chain, evm.New("evm-test")},
		{"receipts", testchain.BuildReceipts().Chain, evm.New("evm-test")},
		{"stablenet", testchain.BuildStableNet().Chain, stablenet.New()},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			srv := testchain.NewServer(sc.chain)
			t.Cleanup(srv.Close)
			src := rpc.New(dial(t, srv.URL()), sc.profile)
			for n := uint64(1); n <= sc.chain.Head(); n++ {
				compare(t, sc.profile, src, n)
			}
		})
	}
	t.Run("recorded arc", func(t *testing.T) {
		for _, n := range []uint64{66904957, 67017992, 67018549, 67018552, 67018564} {
			block, err := os.ReadFile(fmt.Sprintf("../../../x/arc/testdata/block-%d.json", n))
			require.NoError(t, err)
			receipts, err := os.ReadFile(fmt.Sprintf("../../../x/arc/testdata/receipts-%d.json", n))
			require.NoError(t, err)
			p := arc.New()
			compare(t, p, rpc.New(inProcess(t, block, receipts), p), n)
		}
	})
	t.Run("recorded stablenet", func(t *testing.T) {
		raw, err := os.ReadFile("../../../x/stablenet/testdata/live_vectors.json")
		require.NoError(t, err)
		var vectors struct {
			Blocks   map[uint64]json.RawMessage `json:"blocks"`
			Receipts map[uint64]json.RawMessage `json:"receipts"`
		}
		require.NoError(t, json.Unmarshal(raw, &vectors))
		require.NotEmpty(t, vectors.Receipts)
		p := stablenet.New()
		for n, receipts := range vectors.Receipts {
			compare(t, p, rpc.New(inProcess(t, vectors.Blocks[n], receipts), p), n)
		}
	})
	require.Greater(t, compared, 20)
	requireCounted(t, before, 0)
}

// The declared mode keeps the node's positions but takes no removed log.
func TestDeclaredRemovedLogIsRefused(t *testing.T) {
	sc := testchain.BuildReceipts()
	_, proxy := tampered(t, sc.Chain)
	var addresses []common.Address
	var topics []common.Hash
	var height uint64
	for n := uint64(1); n <= sc.Chain.Head(); n++ {
		for _, r := range sc.Chain.Block(n).Receipts {
			for _, l := range r.Logs {
				if len(l.Topics) > 0 {
					addresses, topics, height = []common.Address{l.Address}, []common.Hash{l.Topics[0]}, n
				}
			}
		}
	}
	require.NotZero(t, height)
	proxy.SetAlter(func(method string, _ []json.RawMessage, result json.RawMessage) json.RawMessage {
		if method != "eth_getLogs" {
			return result
		}
		return edit(t, result, func(logs []object) []object {
			require.NotEmpty(t, logs)
			logs[0]["removed"] = true
			return logs
		})
	})
	logs := rpc.NewLogs(rpc.New(dial(t, proxy.URL()), evm.New("evm-test")), addresses, topics)

	for name, read := range map[string]func() error{
		"block": func() error { _, _, err := logs.BlockWithReceipts(context.Background(), height); return err },
		"range": func() error { _, err := logs.LogsInRange(context.Background(), height, height); return err },
	} {
		t.Run(name, func(t *testing.T) {
			err := read()
			require.ErrorIs(t, err, rpc.ErrInconsistentReceipts)
			require.ErrorContains(t, err, "removed")
		})
	}
}
