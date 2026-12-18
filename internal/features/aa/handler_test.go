package aa

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/module"
	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

var update = flag.Bool("update", false, "rewrite testdata golden files")

const (
	scenarioChainID   = 1337
	scenarioBlockNum  = 100
	scenarioBlockTime = 1_700_000_000
	// feeDelegationTxType is the StableNet fee delegation transaction type.
	// go-ethereum cannot decode it, so the view rebuilds it as another type.
	feeDelegationTxType = 0x16
)

// aaPrefixes are the key prefixes the account abstraction features write
// (pkg/storage/schema.go). Block and transaction keys are left out on purpose.
var aaPrefixes = []string{
	"/data/setcode/", "/index/setcode/",
	"/data/module/", "/index/module/",
	"/data/userop/", "/index/userop/",
	"/data/bundler/", "/data/factory/", "/data/paymaster/", "/data/smartaccount/",
}

func word(n uint64) []byte {
	return common.LeftPadBytes(new(big.Int).SetUint64(n).Bytes(), 32)
}

func addrWord(a common.Address) []byte { return common.LeftPadBytes(a.Bytes(), 32) }

func addrTopic(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }

func concat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// scenario is the model block of one test run, with the signed transactions
// the checks refer to.
type scenario struct {
	block    *model.Block
	receipts []*model.Receipt
	setCode  *model.Transaction // transaction 0
	feeDeleg *model.Transaction // transaction 2
}

func signedSetCode(t *testing.T, sender testchain.Account, nonce uint64, auths ...types.SetCodeAuthorization) *model.Transaction {
	t.Helper()
	signer := types.LatestSignerForChainID(big.NewInt(scenarioChainID))
	tx, err := types.SignNewTx(sender.Key, signer, &types.SetCodeTx{
		ChainID:   uint256.NewInt(scenarioChainID),
		Nonce:     nonce,
		GasTipCap: uint256.NewInt(1),
		GasFeeCap: uint256.NewInt(2_000_000_000),
		Gas:       100_000,
		To:        sender.Address,
		AuthList:  auths,
	})
	require.NoError(t, err)
	m, err := gethconv.RecoverTx(tx)
	require.NoError(t, err)
	require.Equal(t, sender.Address, m.From)
	return m
}

func signAuth(t *testing.T, signer testchain.Account, chainID uint64, target common.Address, nonce uint64) types.SetCodeAuthorization {
	t.Helper()
	auth, err := types.SignSetCode(signer.Key, types.SetCodeAuthorization{
		ChainID: *uint256.NewInt(chainID),
		Address: target,
		Nonce:   nonce,
	})
	require.NoError(t, err)
	return auth
}

// legacyModelTx is a transaction built by hand: its Raw is empty, so the
// go-ethereum view rebuilds it as a legacy transaction.
func legacyModelTx(seed byte, from testchain.Account, to common.Address) *model.Transaction {
	return &model.Transaction{
		Hash: common.Hash{0xaa, seed}, Type: types.LegacyTxType, Nonce: uint64(seed),
		From: from.Address, To: &to, Value: big.NewInt(0), Gas: 100_000,
		GasPrice: big.NewInt(1_000_000_000), Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)},
	}
}

// buildScenario builds block 100. Its hash is not the go-ethereum hash and its
// Extra is longer than 32 bytes, as a WBFT header's is. Transactions:
//
//	0 set code, four authorizations, successful
//	1 set code, one authorization, failed receipt
//	2 fee delegation (0x16, undecodable by go-ethereum), EntryPoint v0.7 logs
//	3 legacy, UserOperationEvent of an unknown address
//	4 legacy, module install and uninstall events
//	5 legacy, failed receipt with a module event and a UserOperationEvent
//	6 set code, no receipt
//
// A last receipt belongs to no transaction of the block.
func buildScenario(t *testing.T) *scenario {
	t.Helper()
	acct := func(n uint64) testchain.Account { return testchain.NewAccount(n) }
	sender, bundler, other := acct(1), acct(2), acct(3)
	authA, authB, authD, authFailed, authNoReceipt := acct(10), acct(11), acct(12), acct(13), acct(14)
	target1 := common.HexToAddress("0x00000000000000000000000000000000000d0001")
	entryPoint := common.HexToAddress("0x0000000071727De22E5E9d8BAf0edAc6f37da032")
	unknownEntryPoint := common.HexToAddress("0x00000000000000000000000000000000000e0001")

	unsigned := types.SetCodeAuthorization{ChainID: *uint256.NewInt(1), Address: target1, Nonce: 7} // R = S = 0
	tx0 := signedSetCode(t, sender, 0,
		signAuth(t, authA, 1, target1, 0),          // applied, sets a delegation
		signAuth(t, authB, 0, common.Address{}, 3), // chain id 0, clears a delegation
		unsigned, // authority cannot be recovered
		signAuth(t, authD, 1, target1, ^uint64(0)), // nonce overflow
	)
	tx1 := signedSetCode(t, sender, 1, signAuth(t, authFailed, 1, target1, 5))
	tx6 := signedSetCode(t, sender, 2, signAuth(t, authNoReceipt, 1, target1, 9))

	hexAddr := func(s string) common.Address { return common.HexToAddress(s) }
	factory := hexAddr("0x00000000000000000000000000000000000f0001")
	paymaster := hexAddr("0x00000000000000000000000000000000000f0002")
	smartAccount := hexAddr("0x00000000000000000000000000000000000f0003")
	smartAccount2 := hexAddr("0x00000000000000000000000000000000000f0004")
	opHash1, opHash2, opHash3 := common.Hash{0x01, 0x11}, common.Hash{0x02, 0x22}, common.Hash{0x03, 0x33}

	userOpEvent := func(opHash common.Hash, sender, paymaster common.Address, nonce, success, cost, used uint64) ([]common.Hash, []byte) {
		var pm common.Hash
		if paymaster != (common.Address{}) {
			pm = addrTopic(paymaster)
		}
		return []common.Hash{userop.UserOperationEventSig, opHash, addrTopic(sender), pm},
			concat(word(nonce), word(success), word(cost), word(used))
	}
	revertReason := []byte("AA23 reverted")
	revertData := concat(word(5), word(0x40), word(uint64(len(revertReason))), common.RightPadBytes(revertReason, 32))
	ev1Topics, ev1Data := userOpEvent(opHash1, smartAccount, paymaster, 4, 1, 1_000_000, 90_000)
	ev2Topics, ev2Data := userOpEvent(opHash2, smartAccount2, common.Address{}, 8, 0, 2_000_000, 120_000)

	module1 := hexAddr("0x00000000000000000000000000000000000a0001")
	module2 := hexAddr("0x00000000000000000000000000000000000a0002")
	module3 := hexAddr("0x00000000000000000000000000000000000a0003")
	module4 := hexAddr("0x00000000000000000000000000000000000a0004")
	module5 := hexAddr("0x00000000000000000000000000000000000a0005")
	account1 := hexAddr("0x00000000000000000000000000000000000b0001")
	account2 := hexAddr("0x00000000000000000000000000000000000b0002")

	// Transaction hashes: the signed ones come from go-ethereum, the rest are fixed.
	feeDeleg := &model.Transaction{
		Hash: common.Hash{0x16, 0x16}, Type: feeDelegationTxType, Nonce: 3, From: bundler.Address,
		To: &entryPoint, Value: big.NewInt(0), Gas: 300_000,
		ChainID: big.NewInt(scenarioChainID), GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(2_000_000_000),
		Signature: model.Signature{V: big.NewInt(1), R: big.NewInt(2), S: big.NewInt(3)},
		Raw:       []byte{feeDelegationTxType, 0xc3, 0x01, 0x02, 0x03},
	}
	tx3 := legacyModelTx(3, other, unknownEntryPoint)
	tx4 := legacyModelTx(4, other, account1)
	tx5 := legacyModelTx(5, other, account2)
	txs := []*model.Transaction{tx0, tx1, feeDeleg, tx3, tx4, tx5, tx6}

	blockHash := common.Hash{0xb1, 0x0c, 0x01}
	logIndex := uint(0)
	mkLog := func(tx *model.Transaction, txIndex uint, addr common.Address, topics []common.Hash, data []byte) *model.Log {
		l := &model.Log{
			Address: addr, Topics: topics, Data: data, BlockNumber: scenarioBlockNum, BlockHash: blockHash,
			TxHash: tx.Hash, TxIndex: txIndex, Index: logIndex,
		}
		logIndex++
		return l
	}
	moduleLog := func(tx *model.Transaction, txIndex uint, account common.Address, sig common.Hash, data []byte) *model.Log {
		return mkLog(tx, txIndex, account, []common.Hash{sig}, data)
	}
	receipt := func(tx *model.Transaction, txIndex uint, status uint64, logs ...*model.Log) *model.Receipt {
		return &model.Receipt{
			Status: status, CumulativeGasUsed: 21_000 * uint64(txIndex+1), GasUsed: 21_000,
			EffectiveGasPrice: big.NewInt(1_000_000_000), Logs: append([]*model.Log{}, logs...),
			TxHash: tx.Hash, TxIndex: txIndex, BlockHash: blockHash, BlockNumber: scenarioBlockNum,
		}
	}

	receipts := []*model.Receipt{
		receipt(tx0, 0, model.ReceiptStatusSuccessful),
		receipt(tx1, 1, model.ReceiptStatusFailed),
		receipt(feeDeleg, 2, model.ReceiptStatusSuccessful,
			mkLog(feeDeleg, 2, entryPoint, []common.Hash{userop.AccountDeployedSig, opHash1, addrTopic(smartAccount)},
				concat(addrWord(factory), addrWord(paymaster))),
			mkLog(feeDeleg, 2, entryPoint, []common.Hash{userop.UserOperationRevertReasonSig, opHash1, addrTopic(smartAccount)}, revertData),
			mkLog(feeDeleg, 2, entryPoint, ev1Topics, ev1Data),
			mkLog(feeDeleg, 2, entryPoint, ev2Topics, ev2Data),
			// Three topics: not a UserOperationEvent, skipped.
			mkLog(feeDeleg, 2, entryPoint, []common.Hash{userop.UserOperationEventSig, opHash3, addrTopic(smartAccount)}, concat(word(1), word(1), word(1), word(1))),
			// The same event from an address that is no EntryPoint: ignored.
			mkLog(feeDeleg, 2, unknownEntryPoint, ev1Topics, ev1Data),
		),
		receipt(tx3, 3, model.ReceiptStatusSuccessful,
			mkLog(tx3, 3, unknownEntryPoint, ev2Topics, ev2Data)),
		receipt(tx4, 4, model.ReceiptStatusSuccessful,
			moduleLog(tx4, 4, account1, module.ModuleInstalledSig, concat(word(1), addrWord(module1))),
			moduleLog(tx4, 4, account1, module.ModuleInstalledSig, word(1)), // 32 bytes: malformed
			moduleLog(tx4, 4, account1, module.ModuleInstalledSig, concat(word(2), addrWord(module5))),
			moduleLog(tx4, 4, account1, module.ModuleUninstalledSig, concat(word(1), addrWord(module1))),
			moduleLog(tx4, 4, account2, module.ModuleUninstalledSig, concat(word(1), addrWord(module2))), // never installed
		),
		receipt(tx5, 5, model.ReceiptStatusFailed,
			moduleLog(tx5, 5, account2, module.ModuleInstalledSig, concat(word(1), addrWord(module3))),
			mkLog(tx5, 5, entryPoint, ev1Topics[:3:3], nil), // too few topics: skipped
			mkLog(tx5, 5, entryPoint, func() []common.Hash {
				ts, _ := userOpEvent(opHash3, smartAccount, common.Address{}, 1, 1, 1, 1)
				return ts
			}(),
				concat(word(1), word(1), word(5_000), word(4_000))),
		),
	}
	orphanTx := &model.Transaction{Hash: common.Hash{0xee, 0xee}}
	receipts = append(receipts, receipt(orphanTx, 99, model.ReceiptStatusSuccessful,
		moduleLog(orphanTx, 99, account2, module.ModuleInstalledSig, concat(word(3), addrWord(module4))),
		// A UserOperation in a receipt whose transaction is not in the block:
		// it must not be indexed, like the module log above.
		mkLog(orphanTx, 99, entryPoint, func() []common.Hash {
			ts, _ := userOpEvent(common.Hash{0x04, 0x44}, smartAccount2, common.Address{}, 2, 1, 1, 1)
			return ts
		}(), concat(word(2), word(1), word(7), word(6)))))

	extra := make([]byte, 97)
	for i := range extra {
		extra[i] = byte(i + 1)
	}
	for i, tx := range txs {
		tx.Index = uint(i)
		tx.BlockNumber = scenarioBlockNum
		tx.BlockHash = blockHash
	}
	return &scenario{
		block: &model.Block{
			Number: scenarioBlockNum, Hash: blockHash, ParentHash: common.Hash{0xb1, 0x0c, 0x00},
			Time: scenarioBlockTime, Extra: extra, GasLimit: 30_000_000, Difficulty: big.NewInt(1),
			Transactions: txs,
		},
		receipts: receipts,
		setCode:  tx0,
		feeDeleg: feeDeleg,
	}
}

// featureBlock builds the block the way the production fetcher does: the
// go-ethereum view comes from gethconv. Without view the block holds the
// model only.
func featureBlock(t *testing.T, sc *scenario, withView bool) *feature.Block {
	t.Helper()
	if !withView {
		return &feature.Block{Model: sc.block, Receipts: sc.receipts}
	}
	view, err := gethconv.BlockToGeth(sc.block)
	require.NoError(t, err)
	return &feature.Block{
		Model: sc.block, Receipts: sc.receipts,
		Geth: view, GethReceipts: gethconv.ReceiptsToGeth(sc.receipts),
	}
}

// runScenario indexes the scenario block with the three features and returns
// the account abstraction keys and values in key order.
func runScenario(t *testing.T, withView bool) string {
	t.Helper()
	if os.Getenv("INDEXER_TEST_DRIVER") == "postgres" {
		t.Skip("pebble only: this package has no PostgreSQL test database; TestPostgresMatchesPebble in pkg/app covers driver equivalence of the stored aa data")
	}
	ctx := context.Background()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	sc := buildScenario(t)
	// The block is stored first: values derived from the block time read it,
	// and fall back to the wall clock when it is missing.
	require.NoError(t, db.SetBlock(ctx, sc.block))

	pipeline, err := feature.Build([]string{EIP7702, ERC4337, ERC7579}, feature.Deps{Storage: db})
	require.NoError(t, err)
	b := featureBlock(t, sc, withView)
	require.Len(t, b.Transactions(), 6, "the transaction without a receipt is not paired")
	require.NoError(t, pipeline.HandleBlock(ctx, b))

	var sb strings.Builder
	for _, prefix := range aaPrefixes {
		fmt.Fprintf(&sb, "# %s\n", prefix)
		require.NoError(t, db.Iterate(ctx, []byte(prefix), func(k, v []byte) bool {
			if json.Valid(v) {
				fmt.Fprintf(&sb, "%q = %s\n", k, v)
			} else {
				fmt.Fprintf(&sb, "%q = %x\n", k, v)
			}
			return true
		}))
	}
	return sb.String()
}

// TestHandleBlockGolden pins every key and value the three account
// abstraction features write for one block that holds each case they treat
// differently.
func TestHandleBlockGolden(t *testing.T) {
	got := runScenario(t, true)
	path := filepath.Join("testdata", "handle_block.golden")
	if *update {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "run with -update to create the golden file")
	require.Equal(t, string(want), got, "account abstraction output differs from %s", path)
}

// TestGethViewDiffersFromModel pins where the go-ethereum view of a block is
// not the model: hashes are recomputed, a fee delegation transaction becomes a
// standard one, and a set code transaction keeps its hash and authorizations.
func TestGethViewDiffersFromModel(t *testing.T) {
	sc := buildScenario(t)
	view, err := gethconv.BlockToGeth(sc.block)
	require.NoError(t, err)
	viewTxs := view.Transactions()
	require.Len(t, viewTxs, len(sc.block.Transactions), "the view holds one transaction per model transaction")

	require.NotEqual(t, sc.block.Hash, view.Hash(), "the view recomputes the block hash")
	require.Equal(t, sc.block.Number, view.NumberU64())
	require.Equal(t, sc.block.Time, view.Time())

	t.Run("fee delegation becomes a dynamic fee transaction", func(t *testing.T) {
		got := viewTxs[2]
		require.Equal(t, uint8(types.DynamicFeeTxType), got.Type())
		require.NotEqual(t, sc.feeDeleg.Hash, got.Hash())
		require.NotEqual(t, sc.feeDeleg.Type, got.Type())
	})

	t.Run("set code keeps its hash and authorizations", func(t *testing.T) {
		got := viewTxs[0]
		require.Equal(t, uint8(types.SetCodeTxType), got.Type())
		require.Equal(t, sc.setCode.Hash, got.Hash())
		auths := got.SetCodeAuthorizations()
		require.Len(t, sc.setCode.AuthList, 4)
		require.Len(t, auths, len(sc.setCode.AuthList))
		for i, a := range sc.setCode.AuthList {
			require.Equal(t, gethconv.AuthToGeth(a), auths[i], "authorization %d", i)
			require.NotNil(t, a.ChainID, "authorization %d chain id", i)
			require.NotNil(t, a.R, "authorization %d r", i)
			require.NotNil(t, a.S, "authorization %d s", i)
		}
	})

	t.Run("receipts keep status, hash and logs", func(t *testing.T) {
		got := gethconv.ReceiptsToGeth(sc.receipts)
		require.Len(t, got, len(sc.receipts))
		for i, r := range sc.receipts {
			require.Equal(t, r.Status, got[i].Status)
			require.Equal(t, r.TxHash, got[i].TxHash)
			require.Len(t, got[i].Logs, len(r.Logs))
			for j, l := range r.Logs {
				require.Equal(t, l.Index, got[i].Logs[j].Index)
				require.Equal(t, l.Topics, got[i].Logs[j].Topics)
				require.Equal(t, l.Data, got[i].Logs[j].Data)
				require.Equal(t, l.TxHash, got[i].Logs[j].TxHash)
			}
		}
	})
}

// TestHandleBlockGoldenModelOnly runs the same block without the go-ethereum
// view and requires the same keys and values.
func TestHandleBlockGoldenModelOnly(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "handle_block.golden"))
	require.NoError(t, err)
	require.Equal(t, string(want), runScenario(t, false))
}
