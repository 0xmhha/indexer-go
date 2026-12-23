package jsonv2_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/testchain"
	"github.com/0xmhha/indexer-go/x/arc"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

// knownDifferences lists, per recording, every field in which our JSON
// differs from what a node answered for the same object, with the reason. A
// difference that is not listed fails the test, and so does an entry its
// recording does not show. A path ending in " (null)" is one where the node
// writes null, so that another value under the same name still fails.
var knownDifferences = map[string]map[string]string{
	"stablenet": {
		"block.totalDifficulty":           "the model does not hold it",
		"block.transactions[].extensions": "our addition: senderTransactionHash and feePayerInvalid of fee delegation",
	},
	"arc": {
		"block.transactions[].blockTimestamp": "not part of the shape yet; it is the block's timestamp",
		"receipt.logs[].blockTimestamp":       "not part of the shape yet; it is the block's timestamp",
	},
	"sepolia header": {},
	// pkg/testchain answers with go-ethereum's marshalers.
	"testchain": {
		"block.blobGasUsed (null)":                         "absent value",
		"block.excessBlobGas (null)":                       "absent value",
		"block.parentBeaconBlockRoot (null)":               "absent value",
		"block.requestsHash (null)":                        "absent value",
		"block.withdrawalsRoot (null)":                     "absent value",
		"block.transactions[].maxFeePerGas (null)":         "a legacy transaction has no fee cap",
		"block.transactions[].maxPriorityFeePerGas (null)": "a legacy transaction has no tip cap",
		"block.transactions[].gasPrice (null)":             "the test chain writes null for fee market transactions; we write the price paid",
		"receipt.root":                                     "pre-Byzantium receipts are not indexed; the test chain writes an empty root",
		"receipt.type":                                     "the test chain leaves out type 0x0; we always write it",
		"receipt.logs[].blockTimestamp":                    "not part of the shape yet; the test chain writes 0x0",
	},
}

type differences map[string]string

func (d differences) compare(path string, ours, node any) {
	om, ook := ours.(map[string]any)
	nm, nok := node.(map[string]any)
	if ook && nok {
		for k, v := range nm {
			if o, ok := om[k]; ok {
				d.compare(path+"."+k, o, v)
			} else if v == nil {
				d[path+"."+k+" (null)"] = "missing, node answers null"
			} else {
				d[path+"."+k] = fmt.Sprintf("missing, node answers %v", v)
			}
		}
		for k, v := range om {
			if _, ok := nm[k]; !ok {
				d[path+"."+k] = fmt.Sprintf("extra, we answer %v", v)
			}
		}
		return
	}
	oa, ook := ours.([]any)
	na, nok := node.([]any)
	if ook && nok && len(oa) == len(na) {
		for i := range oa {
			d.compare(path+"[]", oa[i], na[i])
		}
		return
	}
	if !reflect.DeepEqual(ours, node) {
		if node == nil {
			path += " (null)"
		}
		d[path] = fmt.Sprintf("differs: we answer %v, node %v", ours, node)
	}
}

func (d differences) add(t *testing.T, path string, ours, node json.RawMessage) {
	t.Helper()
	var o, n any
	require.NoError(t, json.Unmarshal(ours, &o))
	require.NoError(t, json.Unmarshal(node, &n))
	d.compare(path, o, n)
}

// recorded compares a decoded block and its receipts with the node's answers.
func (d differences) recorded(t *testing.T, b *model.Block, rs []*model.Receipt, block json.RawMessage, receipts []json.RawMessage) {
	t.Helper()
	d.add(t, "block", mustBlock(t, b, jsonv2.BlockOptions{FullTransactions: true, Receipts: rs}), block)
	require.Len(t, receipts, len(rs))
	for i, r := range rs {
		d.add(t, "receipt", mustReceipt(t, r, b.Transactions[i]), receipts[i])
	}
}

type vectors struct {
	Blocks   map[string]json.RawMessage   `json:"blocks"`
	Receipts map[string][]json.RawMessage `json:"receipts"`
}

func stableNetVectors(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("../../../../x/stablenet/testdata/live_vectors.json")
	require.NoError(t, err)
	var v vectors
	require.NoError(t, json.Unmarshal(raw, &v))
	return v
}

// decode decodes a recorded block; receipts are nil when none were recorded.
func (v vectors) decode(t *testing.T, p chains.Profile, n string) (*model.Block, []*model.Receipt) {
	t.Helper()
	b, err := p.DecodeBlock(v.Blocks[n])
	require.NoError(t, err)
	if v.Receipts[n] == nil {
		return b, nil
	}
	list, err := json.Marshal(v.Receipts[n])
	require.NoError(t, err)
	rs, err := p.DecodeReceipts(list)
	require.NoError(t, err)
	return b, rs
}

func readArc(t *testing.T, name string) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile("../../../../x/arc/testdata/" + name + ".json")
	require.NoError(t, err)
	return raw
}

func arcRecording(t *testing.T, p chains.Profile, n string) (*model.Block, []*model.Receipt) {
	t.Helper()
	b, err := p.DecodeBlock(readArc(t, "block-"+n))
	require.NoError(t, err)
	rs, err := p.DecodeReceipts(readArc(t, "receipts-"+n))
	require.NoError(t, err)
	return b, rs
}

func withoutTransactions(t *testing.T, block []byte) json.RawMessage {
	t.Helper()
	m := map[string]json.RawMessage{}
	require.NoError(t, json.Unmarshal(block, &m))
	m["transactions"] = json.RawMessage(`[]`)
	out, err := json.Marshal(m)
	require.NoError(t, err)
	return out
}

func call(t *testing.T, url, method string, params ...any) json.RawMessage {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	require.NoError(t, err)
	res, err := http.Post(url, "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer func() { require.NoError(t, res.Body.Close()) }()
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	var out struct {
		Result json.RawMessage `json:"result"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	require.NotEmpty(t, out.Result, string(raw))
	return out.Result
}

func TestRecordedNodeAnswers(t *testing.T) {
	found := map[string]differences{"stablenet": {}, "arc": {}, "sepolia header": {}, "testchain": {}}

	d := found["stablenet"]
	v := stableNetVectors(t)
	for n := range v.Blocks {
		b, rs := v.decode(t, stablenet.New(), n)
		if rs == nil {
			require.Empty(t, b.Transactions)
			d.add(t, "block", mustBlock(t, b, jsonv2.BlockOptions{}), v.Blocks[n])
			continue
		}
		d.recorded(t, b, rs, v.Blocks[n], v.Receipts[n])
	}

	d = found["arc"]
	for _, n := range []string{"66904957", "67017992", "67018549", "67018552", "67018564"} {
		b, rs := arcRecording(t, arc.New(), n)
		var receipts []json.RawMessage
		require.NoError(t, json.Unmarshal(readArc(t, "receipts-"+n), &receipts))
		d.recorded(t, b, rs, readArc(t, "block-"+n), receipts)
	}

	d = found["sepolia header"]
	sepolia, err := os.ReadFile("../../../chains/evm/testdata/sepolia-header-11901474.json")
	require.NoError(t, err)
	header := withoutTransactions(t, sepolia)
	b, err := evm.New("test").DecodeBlock(header)
	require.NoError(t, err)
	d.add(t, "block", mustBlock(t, b, jsonv2.BlockOptions{}), header)

	d = found["testchain"]
	srv := testchain.NewServer(testchain.BuildDefault().Chain)
	defer srv.Close()
	p := evm.New("test")
	head := hexutil.Uint64(0)
	require.NoError(t, json.Unmarshal(call(t, srv.URL(), "eth_blockNumber"), &head))
	for n := uint64(0); n <= uint64(head); n++ {
		block := call(t, srv.URL(), "eth_getBlockByNumber", hexutil.Uint64(n), true)
		b, err := p.DecodeBlock(block)
		require.NoError(t, err)
		var rs []*model.Receipt
		var receipts []json.RawMessage
		for _, tx := range b.Transactions {
			raw := call(t, srv.URL(), "eth_getTransactionReceipt", tx.Hash)
			var r types.Receipt
			require.NoError(t, r.UnmarshalJSON(raw))
			rs, receipts = append(rs, gethconv.ReceiptFromGeth(&r)), append(receipts, raw)
		}
		d.recorded(t, b, rs, block, receipts)
	}

	for source, d := range found {
		var paths []string
		for path := range d {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			assert.Contains(t, knownDifferences[source], path, "%s %s: %s", source, path, d[path])
		}
		for path := range knownDifferences[source] {
			assert.Contains(t, d, path, "%s no longer shows this difference", source)
		}
	}
}
