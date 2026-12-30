package rpc_test

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	gethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/holiman/uint256"
	"github.com/prometheus/client_golang/prometheus"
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

type object = map[string]any

func edit[T any](t *testing.T, raw json.RawMessage, f func(T) T) json.RawMessage {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(raw, &v))
	out, err := json.Marshal(f(v))
	require.NoError(t, err)
	return out
}

// editBlock alters the answers of eth_getBlockByNumber.
func editBlock(t *testing.T, f func(object)) testchain.Alter {
	return func(method string, _ []json.RawMessage, result json.RawMessage) json.RawMessage {
		if method != "eth_getBlockByNumber" || string(result) == "null" {
			return result
		}
		return edit(t, result, func(b object) object { f(b); return b })
	}
}

// editReceipt alters the receipt of tx, however it was asked for.
func editReceipt(t *testing.T, tx common.Hash, f func(object)) testchain.Alter {
	apply := func(r object) object {
		if r["transactionHash"] == tx.Hex() {
			f(r)
		}
		return r
	}
	return func(method string, _ []json.RawMessage, result json.RawMessage) json.RawMessage {
		if string(result) == "null" {
			return result
		}
		switch method {
		case "eth_getBlockReceipts":
			return edit(t, result, func(rs []object) []object {
				for _, r := range rs {
					apply(r)
				}
				return rs
			})
		case "eth_getTransactionReceipt":
			return edit(t, result, apply)
		}
		return result
	}
}

func both(a, b testchain.Alter) testchain.Alter {
	return func(method string, params []json.RawMessage, result json.RawMessage) json.RawMessage {
		return b(method, params, a(method, params, result))
	}
}

func setLog(f func(log object)) func(object) {
	return func(r object) { f(r["logs"].([]any)[0].(object)) }
}

// blockWithLogs returns a block of at least two transactions whose first
// receipt with logs is receipts[i].
func blockWithLogs(t *testing.T, chain *testchain.Chain) (b *testchain.Block, i int) {
	t.Helper()
	for n := uint64(1); n <= chain.Head(); n++ {
		b := chain.Block(n)
		if len(b.Block.Transactions()) < 2 {
			continue
		}
		for i, r := range b.Receipts {
			if len(r.Logs) > 0 {
				return b, i
			}
		}
	}
	t.Fatal("the chain has no block of two transactions with a log")
	return nil, 0
}

// tampered starts a chain's server behind a proxy that alters its answers.
func tampered(t *testing.T, chain *testchain.Chain) (*testchain.Server, *testchain.Tamper) {
	t.Helper()
	srv := testchain.NewServer(chain)
	t.Cleanup(srv.Close)
	proxy := testchain.NewTamper(srv.URL())
	t.Cleanup(proxy.Close)
	return srv, proxy
}

var receiptPaths = []struct {
	name    string
	disable string
}{
	{"block receipts", ""},
	{"per transaction receipts", "eth_getBlockReceipts"},
}

// requireRefused reads block n and requires the mismatch of commitment.
func requireRefused(t *testing.T, src *rpc.Source, n uint64, commitment chains.Commitment) {
	t.Helper()
	_, rs, err := src.BlockWithReceipts(context.Background(), n)
	require.ErrorIs(t, err, chains.ErrCommitmentMismatch)
	require.Nil(t, rs)
	var mismatch *chains.CommitmentError
	require.ErrorAs(t, err, &mismatch)
	require.Equal(t, commitment, mismatch.Commitment, err.Error())
	require.Equal(t, n, mismatch.Number)
	require.Less(t, len(err.Error()), 300, "the message fits a log line")
}

func TestSourceRefusesAlteredBlock(t *testing.T) {
	chain := testchain.BuildDefault().Chain
	b, i := blockWithLogs(t, chain)
	txs := b.Block.Transactions()
	logTx, lastTx := txs[i].Hash(), txs[len(txs)-1].Hash()

	// A bit the header bloom does not have, so the union changes.
	bit := 0
	for b.Block.Bloom()[bit/8]&(1<<(bit%8)) != 0 {
		bit++
	}
	dropLast := func(method string, _ []json.RawMessage, result json.RawMessage) json.RawMessage {
		if method != "eth_getBlockReceipts" {
			return result
		}
		return edit(t, result, func(rs []object) []object { return rs[:len(rs)-1] })
	}

	cases := []struct {
		name  string
		alter testchain.Alter
		want  chains.Commitment
	}{
		{"one log changed", editReceipt(t, logTx, setLog(func(l object) { l["data"] = "0xabcdef" })), chains.CommitmentReceiptRoot},
		{"transaction removed", both(editBlock(t, func(b object) {
			list := b["transactions"].([]any)
			b["transactions"] = list[:len(list)-1]
		}), dropLast), chains.CommitmentTxRoot},
		{"bloom changed", editReceipt(t, logTx, func(r object) {
			bloom := hexutil.MustDecode(r["logsBloom"].(string))
			bloom[bit/8] |= 1 << (bit % 8)
			r["logsBloom"] = hexutil.Encode(bloom)
		}), chains.CommitmentBloom},
		{"gas changed", editReceipt(t, lastTx, func(r object) {
			gas := hexutil.MustDecodeUint64(r["cumulativeGasUsed"].(string))
			r["cumulativeGasUsed"] = hexutil.EncodeUint64(gas + 1)
		}), chains.CommitmentGasUsed},
		{"block emptied", editBlock(t, func(b object) { b["transactions"] = []any{} }), chains.CommitmentTxRoot},
	}
	for _, path := range receiptPaths {
		for _, tc := range cases {
			t.Run(path.name+"/"+tc.name, func(t *testing.T) {
				srv, proxy := tampered(t, chain)
				if path.disable != "" {
					srv.DisableMethod(path.disable)
				}
				proxy.SetAlter(tc.alter)
				src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test"))
				n := b.Block.NumberU64()
				// The first read finds out how the node answers receipts.
				requireRefused(t, src, n, tc.want)
				requireRefused(t, src, n, tc.want)
			})
		}
	}
}

// counter reads the counter name with the value of its only label, 0 when it
// has not been counted.
func counter(t *testing.T, name, value string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			if m.GetLabel()[0].GetValue() == value {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

const (
	mismatchesTotal  = "indexer_block_commitment_mismatches_total"
	unverifiedTotal  = "indexer_block_commitment_unverified_total"
	unsupportedTotal = "indexer_block_commitment_unsupported_tx_types_total"
)

// Honest blocks of every scenario are read, on both receipt paths.
func TestSourceAcceptsHonestScenarios(t *testing.T) {
	scenarios := []struct {
		name    string
		chain   *testchain.Chain
		profile chains.Profile
	}{
		{"default", testchain.BuildDefault().Chain, evm.New("evm-test")},
		{"default as arc", testchain.BuildDefault().Chain, arc.New()},
		{"load", testchain.BuildLoad(8, 20, 200).Chain, evm.New("evm-test")},
		{"dex", testchain.BuildDEX().Chain, evm.New("evm-test")},
		{"dex load", testchain.BuildDEXLoadMixed(4, 6).Chain, evm.New("evm-test")},
		{"receipts", testchain.BuildReceipts().Chain, evm.New("evm-test")},
		{"stablenet", testchain.BuildStableNet().Chain, stablenet.New()},
	}
	for _, sc := range scenarios {
		for _, path := range receiptPaths {
			t.Run(sc.name+"/"+path.name, func(t *testing.T) {
				srv := testchain.NewServer(sc.chain)
				t.Cleanup(srv.Close)
				if path.disable != "" {
					srv.DisableMethod(path.disable)
				}
				src := rpc.New(dial(t, srv.URL()), sc.profile)
				require.Positive(t, sc.chain.Head())
				for n := uint64(0); n <= sc.chain.Head(); n++ {
					_, _, err := src.BlockWithReceipts(context.Background(), n)
					require.NoError(t, err, "block %d", n)
				}
			})
		}
	}
}

// setTxType reports the transaction tx of a block as one of type typ.
func setTxType(t *testing.T, tx common.Hash, typ string) testchain.Alter {
	return editBlock(t, func(b object) {
		for _, v := range b["transactions"].([]any) {
			if o, ok := v.(object); ok && o["hash"] == tx.Hex() {
				o["type"] = typ
			}
		}
	})
}

// The generic EVM profile does not know every transaction type: a block with
// an unknown one is read without its two roots, and the rest is compared.
func TestOpaqueTransactionSkipsRoots(t *testing.T) {
	chain := testchain.BuildDefault().Chain
	b, i := blockWithLogs(t, chain)
	n := b.Block.NumberU64()
	tx := b.Block.Transactions()[i].Hash()
	opaque := setTxType(t, tx, "0x77")

	_, proxy := tampered(t, chain)
	src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test"))
	read := func(alter testchain.Alter) error {
		proxy.SetAlter(both(opaque, alter))
		_, _, err := src.BlockWithReceipts(context.Background(), n)
		return err
	}

	txRoot, receiptRoot := counter(t, unverifiedTotal, "tx_root"), counter(t, unverifiedTotal, "receipt_root")
	// Log data is under the receipt root only, so it is not checked here.
	require.NoError(t, read(editReceipt(t, tx, setLog(func(l object) { l["data"] = "0xabcdef" }))))
	require.InDelta(t, txRoot+1, counter(t, unverifiedTotal, "tx_root"), 0)
	require.InDelta(t, receiptRoot+1, counter(t, unverifiedTotal, "receipt_root"), 0)

	bloomMismatches := counter(t, mismatchesTotal, "bloom")
	// The receipt keeps its bloom, so only the comparison with its logs sees it.
	err := read(editReceipt(t, tx, setLog(func(l object) { l["address"] = common.HexToAddress("0xdead").Hex() })))
	require.ErrorIs(t, err, chains.ErrCommitmentMismatch)
	require.ErrorContains(t, err, "bloom does not match")
	require.Less(t, len(err.Error()), 300, "the message fits a log line")
	require.InDelta(t, bloomMismatches+1, counter(t, mismatchesTotal, "bloom"), 0)

	last := b.Block.Transactions()[len(b.Block.Transactions())-1].Hash()
	err = read(editReceipt(t, last, func(r object) {
		gas := hexutil.MustDecodeUint64(r["cumulativeGasUsed"].(string))
		r["cumulativeGasUsed"] = hexutil.EncodeUint64(gas + 1)
	}))
	require.ErrorContains(t, err, "gas_used does not match")
}

// A profile that knows every type of its chain refuses a block with another.
func TestUnknownTxTypeRefusedOrSkipped(t *testing.T) {
	cases := []struct {
		name    string
		chain   *testchain.Chain
		profile chains.Profile
		refused bool
	}{
		{"stablenet", testchain.BuildStableNet().Chain, stablenet.New(), true},
		{"arc", testchain.BuildDefault().Chain, arc.New(), true},
		{"evm", testchain.BuildDefault().Chain, evm.New("evm-test"), false},
	}
	for _, tc := range cases {
		for _, path := range receiptPaths {
			t.Run(tc.name+"/"+path.name, func(t *testing.T) {
				srv, proxy := tampered(t, tc.chain)
				if path.disable != "" {
					srv.DisableMethod(path.disable)
				}
				proxy.SetAlter(setTxType(t, tc.chain.Block(1).Block.Transactions()[0].Hash(), "0x77"))
				src := rpc.New(dial(t, proxy.URL()), tc.profile)

				before := counter(t, unsupportedTotal, "0x77")
				_, _, err := src.BlockWithReceipts(context.Background(), 1)
				if !tc.refused {
					require.NoError(t, err)
					require.InDelta(t, before, counter(t, unsupportedTotal, "0x77"), 0)
					return
				}
				require.ErrorIs(t, err, chains.ErrUnsupportedTxType)
				require.NotErrorIs(t, err, chains.ErrCommitmentMismatch)
				require.ErrorContains(t, err, "transaction type 0x77")
				require.InDelta(t, before+1, counter(t, unsupportedTotal, "0x77"), 0)
			})
		}
	}
}

// A block without transactions still states roots, a bloom and gas used.
func TestSourceRefusesAlteredEmptyBlock(t *testing.T) {
	chain := testchain.NewChain(testchain.DefaultChainID, map[common.Address]*big.Int{})
	chain.AddBlock()
	chain.AddBlock()

	// rehash keeps the block hash true to the altered header.
	rehash := func(t *testing.T, b object) {
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		var header types.Header
		require.NoError(t, json.Unmarshal(raw, &header))
		b["hash"] = header.Hash().Hex()
	}
	bloom := make([]byte, types.BloomByteLength)
	bloom[7] = 1
	cases := []struct {
		field, value string
		want         chains.Commitment
	}{
		{"receiptsRoot", common.HexToHash("0x01").Hex(), chains.CommitmentReceiptRoot},
		{"logsBloom", hexutil.Encode(bloom), chains.CommitmentBloom},
		{"gasUsed", "0x5208", chains.CommitmentGasUsed},
		{"transactionsRoot", common.HexToHash("0x01").Hex(), chains.CommitmentTxRoot},
	}
	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			_, proxy := tampered(t, chain)
			proxy.SetAlter(editBlock(t, func(b object) {
				b[tc.field] = tc.value
				rehash(t, b)
			}))
			src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test"))
			requireRefused(t, src, 1, tc.want)

			b, err := src.Block(context.Background(), 1)
			require.NoError(t, err, "a block read alone is not compared")
			_, err = src.Receipts(context.Background(), b)
			require.ErrorIs(t, err, chains.ErrCommitmentMismatch)
		})
	}
}

func TestSourceRefusesReceiptTypeChange(t *testing.T) {
	chain := testchain.BuildDefault().Chain
	b, i := blockWithLogs(t, chain)
	_, proxy := tampered(t, chain)
	proxy.SetAlter(editReceipt(t, b.Block.Transactions()[i].Hash(), func(r object) {
		if r["type"] == "0x1" {
			r["type"] = "0x2"
		} else {
			r["type"] = "0x1"
		}
	}))
	requireRefused(t, rpc.New(dial(t, proxy.URL()), evm.New("evm-test")), b.Block.NumberU64(), chains.CommitmentReceiptRoot)
}

// Receipts read again, after a node answered the batch without them, are
// compared like the first ones.
func TestSourceChecksRereadReceipts(t *testing.T) {
	chain := testchain.BuildDefault().Chain
	b, i := blockWithLogs(t, chain)
	alterLog := editReceipt(t, b.Block.Transactions()[i].Hash(), setLog(func(l object) { l["data"] = "0xabcdef" }))

	for name, nulls := range map[string]int{"per block": 1, "per transaction": 2} {
		t.Run(name, func(t *testing.T) {
			srv, proxy := tampered(t, chain)
			asked := 0
			proxy.SetAlter(func(method string, params []json.RawMessage, result json.RawMessage) json.RawMessage {
				if method == "eth_getBlockReceipts" {
					if asked++; asked <= nulls {
						return json.RawMessage("null")
					}
				}
				return alterLog(method, params, result)
			})
			src := rpc.New(dial(t, proxy.URL()), evm.New("evm-test"))
			requireRefused(t, src, b.Block.NumberU64(), chains.CommitmentReceiptRoot)
			require.Equal(t, 2, srv.Calls()["eth_getBlockReceipts"])
			require.Equal(t, nulls == 2, srv.Calls()["eth_getTransactionReceipt"] > 0)
		})
	}
}

// Many goroutines reading blocks with unknown types get one warning a type.
func TestUnknownTypeWarnedOnceConcurrently(t *testing.T) {
	chain := testchain.BuildDefault().Chain
	_, proxy := tampered(t, chain)
	proxy.SetAlter(both(
		setTxType(t, chain.Block(1).Block.Transactions()[0].Hash(), "0x77"),
		setTxType(t, chain.Block(2).Block.Transactions()[0].Hash(), "0x78"),
	))

	core, logs := observer.New(zap.WarnLevel)
	// A few connections, so that repeated runs do not use up the local ports.
	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 8, MaxIdleConnsPerHost: 8}}
	t.Cleanup(client.CloseIdleConnections)
	c, err := gethrpc.DialOptions(context.Background(), proxy.URL(), gethrpc.WithHTTPClient(client))
	require.NoError(t, err)
	t.Cleanup(c.Close)
	src := rpc.New(c, evm.New("evm-test"))
	src.SetLogger(zap.New(core))

	start := make(chan struct{})
	errs := make(chan error, 32)
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := src.BlockWithReceipts(context.Background(), uint64(1+i%2))
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	var warned []any
	for _, e := range logs.All() {
		warned = append(warned, e.ContextMap()["tx_type"])
	}
	require.ElementsMatch(t, []any{"0x77", "0x78"}, warned)
}

// hidden keeps only the methods of chains.Profile, so the optional
// interfaces of the profile inside are not seen.
type hidden struct{ chains.Profile }

func TestProfileCanTurnCommitmentCheckOff(t *testing.T) {
	chain := testchain.BuildDefault().Chain
	b, i := blockWithLogs(t, chain)
	n := b.Block.NumberU64()
	tx := b.Block.Transactions()[i].Hash()
	alterLog := editReceipt(t, tx, setLog(func(l object) { l["data"] = "0xabcdef" }))

	read := func(profile chains.Profile, alter testchain.Alter) ([]observer.LoggedEntry, error) {
		_, proxy := tampered(t, chain)
		proxy.SetAlter(alter)
		core, logs := observer.New(zap.WarnLevel)
		src := rpc.New(dial(t, proxy.URL()), profile)
		src.SetLogger(zap.New(core))
		_, _, err := src.BlockWithReceipts(context.Background(), n)
		return logs.All(), err
	}

	off := evm.New("evm-off", evm.WithUnknownTxTypesRefused(), evm.WithCommitmentCheck(false))
	for name, alter := range map[string]testchain.Alter{"log": alterLog, "unknown type": setTxType(t, tx, "0x77")} {
		logs, err := read(off, alter)
		require.NoError(t, err, name)
		require.Len(t, logs, 1, name)
		require.Equal(t, "evm-off", logs[0].ContextMap()["profile"])
	}

	// A profile without the interfaces is verified and refuses no type.
	plain := hidden{evm.New("evm-hidden", evm.WithUnknownTxTypesRefused(), evm.WithCommitmentCheck(false))}
	_, err := read(plain, alterLog)
	require.ErrorIs(t, err, chains.ErrCommitmentMismatch)
	_, err = read(plain, setTxType(t, tx, "0x77"))
	require.NoError(t, err)
}

// The declared mode reads headers without their transactions, so there is
// nothing to compare them with.
func TestDeclaredHeadersAreNotVerified(t *testing.T) {
	chain := testchain.BuildDefault().Chain
	srv := testchain.NewServer(chain)
	t.Cleanup(srv.Close)
	logs := rpc.NewLogs(rpc.New(dial(t, srv.URL()), arc.New()), nil, nil)
	b, _ := blockWithLogs(t, chain)
	n := b.Block.NumberU64()

	headers, err := logs.Headers(context.Background(), []uint64{n})
	require.NoError(t, err)
	require.Empty(t, headers[n].Transactions)
	_, _, err = logs.BlockWithReceipts(context.Background(), n)
	require.NoError(t, err)
}

// typedChain has a block 1 with one transaction of each type 0 to 4, in that
// order.
func typedChain(t *testing.T) *testchain.Chain {
	t.Helper()
	a, b := testchain.NewAccount(1), testchain.NewAccount(2)
	chain := testchain.NewChain(testchain.DefaultChainID, map[common.Address]*big.Int{a.Address: new(big.Int).Lsh(big.NewInt(1), 80)})
	id := uint256.NewInt(testchain.DefaultChainID)
	auth, err := types.SignSetCode(b.Key, types.SetCodeAuthorization{ChainID: *id, Address: b.Address})
	require.NoError(t, err)
	price := big.NewInt(2_000_000_000)
	chain.AddBlock(
		testchain.TxSpec{From: a, Tx: &types.LegacyTx{To: &b.Address, Gas: 21000, GasPrice: price}},
		testchain.TxSpec{From: a, Tx: &types.AccessListTx{To: &b.Address, Gas: 30000, GasPrice: price}},
		testchain.TxSpec{From: a, Tx: &types.DynamicFeeTx{To: &b.Address, Gas: 21000, GasTipCap: big.NewInt(1), GasFeeCap: price}},
		testchain.TxSpec{From: a, Tx: &types.BlobTx{To: b.Address, Gas: 21000, GasTipCap: uint256.NewInt(1), GasFeeCap: uint256.NewInt(2_000_000_000),
			BlobFeeCap: uint256.NewInt(1_000_000_000), BlobHashes: []common.Hash{crypto.Keccak256Hash([]byte("blob"))}}},
		testchain.TxSpec{From: a, Tx: &types.SetCodeTx{ChainID: id, To: b.Address, Gas: 50000, GasTipCap: uint256.NewInt(1),
			GasFeeCap: uint256.NewInt(2_000_000_000), AuthList: []types.SetCodeAuthorization{auth}}},
	)
	for i, tx := range chain.Block(1).Block.Transactions() {
		require.Equal(t, uint8(i), tx.Type())
	}
	return chain
}

// setReceiptTypes reports the type of each receipt named in types (by
// position in the block) as given; "" removes the field.
func setReceiptTypes(t *testing.T, chain *testchain.Chain, values map[int]string) testchain.Alter {
	alter := func(_ string, _ []json.RawMessage, result json.RawMessage) json.RawMessage { return result }
	for i, value := range values {
		alter = both(alter, editReceipt(t, chain.Block(1).Block.Transactions()[i].Hash(), func(r object) {
			if value == "" {
				delete(r, "type")
			} else {
				r["type"] = value
			}
		}))
	}
	return alter
}

// readTypes reads block 1 through profile behind alter and returns the types
// of its receipts.
func readTypes(t *testing.T, chain *testchain.Chain, profile chains.Profile, disable string, alter testchain.Alter) ([]uint8, error) {
	t.Helper()
	srv, proxy := tampered(t, chain)
	if disable != "" {
		srv.DisableMethod(disable)
	}
	proxy.SetAlter(alter)
	_, rs, err := rpc.New(dial(t, proxy.URL()), profile).BlockWithReceipts(context.Background(), 1)
	var out []uint8
	for _, r := range rs {
		out = append(out, r.Type)
	}
	return out, err
}

// Some nodes leave the type out of a receipt. It takes its transaction's
// type, which the receipt root then has to match.
func TestReceiptWithoutTypeTakesTheTransactionType(t *testing.T) {
	chain := typedChain(t)
	want := []uint8{0, 1, 2, 3, 4}
	profiles := map[string]chains.Profile{
		"verified":     evm.New("evm-test"),
		"not verified": evm.New("evm-off", evm.WithCommitmentCheck(false)),
	}
	for _, path := range receiptPaths {
		for name, profile := range profiles {
			for field, value := range map[string]string{"absent": "", "zero": "0x0"} {
				t.Run(path.name+"/"+name+"/"+field, func(t *testing.T) {
					got, err := readTypes(t, chain, profile, path.disable,
						setReceiptTypes(t, chain, map[int]string{1: value, 2: value, 3: value, 4: value}))
					require.NoError(t, err)
					require.Equal(t, want, got)
				})
			}
		}
	}
}

// A type the receipt does state is not replaced.
func TestReceiptOfAnotherTypeIsRefused(t *testing.T) {
	chain := typedChain(t)
	cases := map[string]struct {
		receipt int
		value   string
		stored  []uint8 // without verification
	}{
		"type 1 says 2": {1, "0x2", []uint8{0, 2, 2, 3, 4}},
		"type 2 says 1": {2, "0x1", []uint8{0, 1, 1, 3, 4}},
		"type 3 says 2": {3, "0x2", []uint8{0, 1, 2, 2, 4}},
		"type 4 says 3": {4, "0x3", []uint8{0, 1, 2, 3, 3}},
		"legacy says 2": {0, "0x2", []uint8{2, 1, 2, 3, 4}},
	}
	for _, path := range receiptPaths {
		for name, tc := range cases {
			t.Run(path.name+"/"+name, func(t *testing.T) {
				alter := setReceiptTypes(t, chain, map[int]string{tc.receipt: tc.value})
				_, err := readTypes(t, chain, evm.New("evm-test"), path.disable, alter)
				var mismatch *chains.CommitmentError
				require.ErrorAs(t, err, &mismatch)
				require.Equal(t, chains.CommitmentReceiptRoot, mismatch.Commitment)

				got, err := readTypes(t, chain, evm.New("evm-off", evm.WithCommitmentCheck(false)), path.disable, alter)
				require.NoError(t, err)
				require.Equal(t, tc.stored, got)
			})
		}
	}
}

// The warning is about the roots, so it stays true when the block is refused
// for another value. A profile that refuses the type logs no warning: the
// error says why.
func TestUnknownTypeWarningWhenTheBlockIsRefused(t *testing.T) {
	chain := typedChain(t)
	unknown := setTxType(t, chain.Block(1).Block.Transactions()[0].Hash(), "0x77")
	moreGas := editReceipt(t, chain.Block(1).Block.Transactions()[4].Hash(), func(r object) {
		r["cumulativeGasUsed"] = "0xffffff"
	})
	read := func(profile chains.Profile) ([]observer.LoggedEntry, error) {
		_, proxy := tampered(t, chain)
		proxy.SetAlter(both(unknown, moreGas))
		core, logs := observer.New(zap.WarnLevel)
		src := rpc.New(dial(t, proxy.URL()), profile)
		src.SetLogger(zap.New(core))
		_, _, err := src.BlockWithReceipts(context.Background(), 1)
		return logs.All(), err
	}

	logs, err := read(evm.New("evm-test"))
	require.ErrorIs(t, err, chains.ErrCommitmentMismatch)
	require.Len(t, logs, 1)
	require.Equal(t, "Unknown transaction type: the transaction and receipt roots of a block that holds one are not compared with its header", logs[0].Message)

	logs, err = read(evm.New("evm-strict", evm.WithUnknownTxTypesRefused()))
	require.ErrorIs(t, err, chains.ErrUnsupportedTxType)
	require.Empty(t, logs)
}

// A custom decoder that does not fill Raw gives a transaction that cannot be
// encoded, although it is not opaque: it counts as unknown.
func TestTransactionWithoutRawCountsAsUnknown(t *testing.T) {
	noRaw := evm.WithTxDecoder(types.DynamicFeeTxType, func(raw json.RawMessage) (*model.Transaction, error) {
		tx, err := evm.DecodeOpaque(raw)
		if tx != nil {
			tx.Opaque = false
		}
		return tx, err
	})
	chain := typedChain(t)
	read := func(profile chains.Profile) error {
		_, err := readTypes(t, chain, profile, "", nil)
		return err
	}

	before := counter(t, unverifiedTotal, "tx_root")
	require.NoError(t, read(evm.New("evm-raw", noRaw)))
	require.InDelta(t, before+1, counter(t, unverifiedTotal, "tx_root"), 0)

	err := read(evm.New("evm-raw-strict", noRaw, evm.WithUnknownTxTypesRefused()))
	require.ErrorIs(t, err, chains.ErrUnsupportedTxType)
	require.ErrorContains(t, err, "transaction type 0x02")
}
