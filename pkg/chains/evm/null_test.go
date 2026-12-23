package evm_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// chainJSON returns the block and receipts answers of every block of the
// reference test chain.
func chainJSON(tb testing.TB) (blocks, receipts []json.RawMessage) {
	tb.Helper()
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	c, err := rpc.Dial(srv.URL())
	require.NoError(tb, err)
	defer c.Close()
	for n := uint64(0); n <= sc.Chain.Head(); n++ {
		var b, r json.RawMessage
		num := hexutil.EncodeUint64(n)
		require.NoError(tb, c.CallContext(context.Background(), &b, "eth_getBlockByNumber", num, true))
		require.NoError(tb, c.CallContext(context.Background(), &r, "eth_getBlockReceipts", num))
		blocks, receipts = append(blocks, b), append(receipts, r)
	}
	return blocks, receipts
}

// edit decodes raw, applies f and encodes it again.
func edit[T any](t *testing.T, raw json.RawMessage, f func(T)) json.RawMessage {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(raw, &v))
	f(v)
	out, err := json.Marshal(v)
	require.NoError(t, err)
	return out
}

// TestNullEntriesInBlock: a null element of a block's lists is an error that
// names the list.
func TestNullEntriesInBlock(t *testing.T) {
	blocks, _ := chainJSON(t)
	tx := func(b map[string]any) map[string]any { return b["transactions"].([]any)[0].(map[string]any) }
	for name, tc := range map[string]struct {
		block int
		edit  func(map[string]any)
		want  string
	}{
		"transactions":      {1, func(b map[string]any) { b["transactions"].([]any)[1] = nil }, "tx 1: null entry in transactions"},
		"withdrawals":       {1, func(b map[string]any) { b["withdrawals"] = []any{nil} }, "withdrawals[0] is null"},
		"uncles":            {1, func(b map[string]any) { b["uncles"] = []any{nil} }, "uncles"},
		"accessList":        {1, func(b map[string]any) { tx(b)["type"], tx(b)["accessList"] = "0x2", []any{nil} }, "address"},
		"authorizationList": {7, func(b map[string]any) { tx(b)["authorizationList"] = []any{nil} }, "SetCodeAuthorization"},
	} {
		t.Run(name, func(t *testing.T) {
			p := evm.New("test")
			_, err := p.DecodeBlock(blocks[tc.block])
			require.NoError(t, err)
			_, err = p.DecodeBlock(edit(t, blocks[tc.block], tc.edit))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

// TestNullEntriesInReceipts: a null receipt or log is an error that names it.
func TestNullEntriesInReceipts(t *testing.T) {
	_, receipts := chainJSON(t)
	// The first block whose first receipt carries a log.
	var withLog json.RawMessage
	for _, raw := range receipts {
		var rs []struct{ Logs []json.RawMessage }
		require.NoError(t, json.Unmarshal(raw, &rs))
		if len(rs) > 0 && len(rs[0].Logs) > 0 {
			withLog = raw
			break
		}
	}
	require.NotNil(t, withLog)
	for name, tc := range map[string]struct {
		edit func([]any)
		want string
	}{
		"receipt": {func(rs []any) { rs[0] = nil }, "receipt 0: null entry in receipts"},
		"log":     {func(rs []any) { rs[0].(map[string]any)["logs"] = []any{nil} }, "receipt 0: logs[0] is null"},
		"topic": {func(rs []any) {
			rs[0].(map[string]any)["logs"].([]any)[0].(map[string]any)["topics"] = []any{nil}
		}, "topics"},
	} {
		t.Run(name, func(t *testing.T) {
			p := evm.New("test")
			_, err := p.DecodeReceipts(withLog)
			require.NoError(t, err)
			_, err = p.DecodeReceipts(edit(t, withLog, tc.edit))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func FuzzDecodeBlock(f *testing.F) {
	blocks, _ := chainJSON(f)
	for _, b := range blocks[:8] {
		f.Add([]byte(b))
	}
	f.Add([]byte(`{"transactions":[null],"withdrawals":[null],"uncles":[null]}`))
	p := evm.New("test")
	f.Fuzz(func(t *testing.T, raw []byte) {
		b, err := p.DecodeBlock(raw)
		if err == nil && b == nil {
			t.Fatal("no block and no error")
		}
	})
}

func FuzzDecodeReceipts(f *testing.F) {
	_, receipts := chainJSON(f)
	for _, r := range receipts[:8] {
		f.Add([]byte(r))
	}
	f.Add([]byte(`[null]`))
	p := evm.New("test")
	f.Fuzz(func(t *testing.T, raw []byte) {
		rs, err := p.DecodeReceipts(raw)
		if err != nil {
			return
		}
		for _, r := range rs {
			for _, l := range r.Logs {
				_ = l.Address
			}
		}
	})
}
