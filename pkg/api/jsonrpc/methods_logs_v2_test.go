package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// chainLogStore holds a chain of blocks 0..head, one log in each block but
// the genesis. When fail is set every read but the latest height fails; when
// failHeight is set that one does too.
type chainLogStore struct {
	*mockStorage
	head       uint64
	empty      bool
	fail       bool
	failHeight bool
	// replaced makes the logs those of other blocks, as when a
	// reorganization runs between two reads.
	replaced bool
}

func testBlockHash(n uint64) common.Hash {
	return common.BigToHash(new(big.Int).SetUint64(0xb10c00 + n))
}

var (
	testEmitter = common.HexToAddress("0xAbCdEf0123456789aBcDeF0123456789AbCdEf01")
	testTopic   = common.HexToHash("0xDDf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef")
)

func testLog(n uint64) *model.Log {
	return &model.Log{Address: testEmitter, Topics: []common.Hash{testTopic}, Data: []byte{0xab},
		BlockNumber: n, BlockHash: testBlockHash(n), TxHash: common.HexToHash("0xfeed"), Index: 0}
}

func (s *chainLogStore) GetLatestHeight(context.Context) (uint64, error) {
	if s.failHeight {
		return 0, storeFailure()
	}
	if s.empty {
		return 0, port.ErrNotFound
	}
	return s.head, nil
}

func (s *chainLogStore) GetBlock(_ context.Context, n uint64) (*model.Block, error) {
	if s.fail {
		return nil, storeFailure()
	}
	if s.empty || n > s.head {
		return nil, port.ErrNotFound
	}
	return &model.Block{Number: n, Hash: testBlockHash(n), ParentHash: testBlockHash(n - 1)}, nil
}

func (s *chainLogStore) GetBlockByHash(ctx context.Context, hash common.Hash) (*model.Block, error) {
	if s.fail {
		return nil, storeFailure()
	}
	for n := uint64(0); n <= s.head; n++ {
		if testBlockHash(n) == hash {
			return s.GetBlock(ctx, n)
		}
	}
	return nil, port.ErrNotFound
}

func (s *chainLogStore) GetLogs(_ context.Context, f *port.LogFilter) ([]*model.Log, error) {
	if s.fail {
		return nil, storeFailure()
	}
	to := f.ToBlock
	if to == 0 || to > s.head {
		to = s.head
	}
	var out []*model.Log
	for n := max(f.FromBlock, 1); n <= to; n++ {
		l := testLog(n)
		if s.replaced {
			l.BlockHash = common.Hash{1}
		}
		if f.Matches(l) {
			out = append(out, l)
		}
	}
	return out, nil
}

func newChainLogServer(t *testing.T, head uint64) (*Server, *chainLogStore) {
	t.Helper()
	store := &chainLogStore{mockStorage: &mockStorage{}, head: head}
	s := NewServer(store, zap.NewNop())
	t.Cleanup(s.Close)
	return s, store
}

// rpcBody sends one call and returns the whole response body.
func rpcBody(t *testing.T, h http.Handler, method, params string) string {
	t.Helper()
	w := post(h, `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`)
	require.Equal(t, http.StatusOK, w.Code)
	return strings.TrimSuffix(w.Body.String(), "\n")
}

func resultOf(result string) string { return `{"jsonrpc":"2.0","result":` + result + `,"id":1}` }

// v2Log is the version 2 form of testLog(n).
func v2Log(n uint64, removed bool) string {
	return fmt.Sprintf(`{"address":"0xabcdef0123456789abcdef0123456789abcdef01",`+
		`"topics":["%s"],"data":"0xab","blockNumber":"0x%x","transactionHash":"%s",`+
		`"transactionIndex":"0x0","blockHash":"%s","logIndex":"0x0","removed":%t}`,
		testTopic.Hex(), n, common.HexToHash("0xfeed").Hex(), testBlockHash(n).Hex(), removed)
}

// v1Log is the version 1 form of testLog(n).
func v1Log(n uint64) string {
	return fmt.Sprintf(`{"address":"%s","blockHash":"%s","blockNumber":"0x%x","data":"0xab","logIndex":"0x0",`+
		`"removed":false,"topics":["%s"],"transactionHash":"%s","transactionIndex":"0x0"}`,
		testEmitter.Hex(), testBlockHash(n).Hex(), n, testTopic.Hex(), common.HexToHash("0xfeed").Hex())
}

func list(items ...string) string { return "[" + strings.Join(items, ",") + "]" }

func TestV2GetLogs(t *testing.T) {
	s, _ := newChainLogServer(t, 3)
	v2 := s.V2()
	tests := []struct {
		name, params, want string
	}{
		{"range", `[{"fromBlock":"0x1","toBlock":"0x2"}]`, list(v2Log(1, false), v2Log(2, false))},
		{"both default to latest", `[{}]`, list(v2Log(3, false))},
		{"from earliest", `[{"fromBlock":"earliest"}]`, list(v2Log(1, false), v2Log(2, false), v2Log(3, false))},
		{"the genesis alone", `[{"fromBlock":"earliest","toBlock":"earliest"}]`, `[]`},
		{"block 0 is not the open end", `[{"toBlock":"0x0","fromBlock":"0x0"}]`, `[]`},
		{"null members are absent", `[{"fromBlock":null,"toBlock":null,"address":null,"topics":null,"blockHash":null}]`, list(v2Log(3, false))},
		{"address and topic", `[{"address":"` + testEmitter.Hex() + `","topics":["` + testTopic.Hex() + `",null]}]`, list(v2Log(3, false))},
		{"other topic", `[{"topics":["` + testBlockHash(1).Hex() + `"]}]`, `[]`},
		{"address list and topic list", `[{"address":["` + strings.ToLower(testEmitter.Hex()) + `"],"topics":[["` + testTopic.Hex() + `"]]}]`, list(v2Log(3, false))},
		{"other address", `[{"address":"0x0000000000000000000000000000000000000001"}]`, `[]`},
		{"block hash", `[{"blockHash":"` + testBlockHash(2).Hex() + `"}]`, list(v2Log(2, false))},
		{"genesis hash", `[{"blockHash":"` + testBlockHash(0).Hex() + `"}]`, `[]`},
		{"unknown block hash", `[{"blockHash":"` + common.HexToHash("0x99").Hex() + `"}]`, `null`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, resultOf(tc.want), rpcBody(t, v2, "eth_getLogs", tc.params))
		})
	}
}

func TestV2LogFilterRefusals(t *testing.T) {
	s, _ := newChainLogServer(t, 3)
	v2 := s.V2()
	hash := testBlockHash(1).Hex()
	addr := testEmitter.Hex()
	refused := func(data string) string {
		quoted, err := json.Marshal(data)
		require.NoError(t, err)
		return `{"jsonrpc":"2.0","error":{"code":-32602,"message":"invalid params","data":` + string(quoted) + `},"id":1}`
	}
	many := func(n int, v string) string {
		return strings.TrimSuffix(strings.Repeat(`"`+v+`",`, n), ",")
	}
	shared := []struct {
		name, params, want string
	}{
		{"no params", `[]`, refused("missing filter")},
		{"null filter", `[null]`, refused("missing filter")},
		{"by name", `{"filter":{}}`, refused("params must be an array")},
		{"two params", `[{},{}]`, refused("too many params: at most 1")},
		{"not an object", `["latest"]`, refused("filter must be an object")},
		{"unknown member", `[{"decode":true}]`, refused(`unknown member "decode"`)},
		{"member in another case", `[{"Address":"` + addr + `"}]`, refused(`unknown member "Address"`)},
		{"repeated member", `[{"toBlock":"latest","toBlock":"latest"}]`, refused(`repeated member "toBlock"`)},
		{"decimal block", `[{"fromBlock":"1"}]`, refused(`fromBlock must be a hex quantity such as "0x1a", without leading zeros`)},
		{"number block", `[{"toBlock":1}]`, refused("toBlock must be a string")},
		{"leading zero", `[{"toBlock":"0x01"}]`, refused(`toBlock must be a hex quantity such as "0x1a", without leading zeros`)},
		{"pending", `[{"toBlock":"pending"}]`, refused(`toBlock "pending" is not supported: use "latest", "earliest" or a number`)},
		{"short address", `[{"address":"0x01"}]`, refused("address must be 20 bytes in hex with 0x")},
		{"address of another kind", `[{"address":1}]`, refused("address must be an address or an array of addresses")},
		{"bad address in a list", `[{"address":["` + addr + `",null]}]`, refused("address[1] must be a string")},
		{"topics of another kind", `[{"topics":"` + hash + `"}]`, refused("topics must be an array")},
		{"short topic", `[{"topics":["0x01"]}]`, refused("topics[0] must be 32 bytes in hex with 0x")},
		{"topic of another kind", `[{"topics":[null,1]}]`, refused("topics[1] must be a hash, an array of hashes or null")},
		{"null in a position", `[{"topics":[["` + hash + `",null]]}]`, refused("topics[0][1] must be a string")},
		{"too many positions", `[{"topics":[null,null,null,null,null]}]`,
			`{"jsonrpc":"2.0","error":{"code":-32602,"message":"too many topic positions (max 4)"},"id":1}`},
		{"too many values", `[{"topics":[[` + many(maxLogFilterTopicValues+1, hash) + `]]}]`,
			`{"jsonrpc":"2.0","error":{"code":-32602,"message":"too many values in a topic position (max 1000)"},"id":1}`},
		{"too many addresses", `[{"address":[` + many(maxLogFilterAddresses+1, addr) + `]}]`,
			`{"jsonrpc":"2.0","error":{"code":-32602,"message":"too many addresses (max 1000)"},"id":1}`},
		{"inverted range", `[{"fromBlock":"0x2","toBlock":"0x1"}]`,
			`{"jsonrpc":"2.0","error":{"code":-32000,"message":"invalid block range params"},"id":1}`},
		{"to the genesis from above", `[{"fromBlock":"0x1","toBlock":"earliest"}]`,
			`{"jsonrpc":"2.0","error":{"code":-32000,"message":"invalid block range params"},"id":1}`},
	}
	for _, method := range []string{"eth_getLogs", "eth_newFilter"} {
		for _, tc := range shared {
			t.Run(method+" "+tc.name, func(t *testing.T) {
				assert.Equal(t, tc.want, rpcBody(t, v2, method, tc.params))
			})
		}
	}
	t.Run("eth_getLogs block hash with a range", func(t *testing.T) {
		assert.Equal(t, refused("cannot specify both blockHash and block range"),
			rpcBody(t, v2, "eth_getLogs", `[{"blockHash":"`+hash+`","toBlock":"latest"}]`))
		assert.Equal(t, refused("blockHash must be 32 bytes in hex with 0x"),
			rpcBody(t, v2, "eth_getLogs", `[{"blockHash":"0x12"}]`))
	})
	t.Run("eth_newFilter takes no blockHash", func(t *testing.T) {
		assert.Equal(t, refused(`unknown member "blockHash"`), rpcBody(t, v2, "eth_newFilter", `[{"blockHash":"`+hash+`"}]`))
	})
	t.Run("eth_newFilter of the genesis alone", func(t *testing.T) {
		assert.Equal(t, refused("toBlock 0 leaves a filter no block with logs"),
			rpcBody(t, v2, "eth_newFilter", `[{"fromBlock":"earliest","toBlock":"0x0"}]`))
	})
	t.Run("filter ids", func(t *testing.T) {
		for _, method := range []string{"eth_uninstallFilter", "eth_getFilterChanges", "eth_getFilterLogs"} {
			assert.Equal(t, refused("missing filterId"), rpcBody(t, v2, method, `[]`), method)
			assert.Equal(t, refused("filterId must be a string"), rpcBody(t, v2, method, `[1]`), method)
			assert.Equal(t, refused("too many params: at most 1"), rpcBody(t, v2, method, `["a","b"]`), method)
		}
		for _, method := range []string{"eth_getFilterChanges", "eth_getFilterLogs"} {
			assert.Equal(t, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"filter 0x1 not found"},"id":1}`,
				rpcBody(t, v2, method, `["0x1"]`), method)
			long := strings.Repeat("a", 1000)
			assert.Equal(t, `{"jsonrpc":"2.0","error":{"code":-32000,"message":"filter `+long[:maxEchoedName]+`... not found"},"id":1}`,
				rpcBody(t, v2, method, `["`+long+`"]`), method)
		}
		assert.Equal(t, resultOf("false"), rpcBody(t, v2, "eth_uninstallFilter", `["0x1"]`))
	})
	t.Run("methods without params", func(t *testing.T) {
		for _, method := range []string{"eth_newBlockFilter", "eth_newPendingTransactionFilter"} {
			assert.Equal(t, refused("the method takes no params"), rpcBody(t, v2, method, `["x"]`), method)
		}
	})
}

// newID creates a filter over h and returns its id.
func newID(t *testing.T, h http.Handler, method, params string) string {
	t.Helper()
	var resp struct {
		Result string
		Error  *Error
	}
	require.NoError(t, json.Unmarshal([]byte(rpcBody(t, h, method, params)), &resp))
	require.Nil(t, resp.Error)
	require.NotEmpty(t, resp.Result)
	return resp.Result
}

// Filters are shared by the paths, and the path of a poll decides the form.
func TestFilterFormFollowsThePoll(t *testing.T) {
	s, store := newChainLogServer(t, 1)
	v2 := s.V2()
	logs1 := newID(t, s, "eth_newFilter", `[{"fromBlock":"0x1","toBlock":"0x9"}]`)
	logs2 := newID(t, v2, "eth_newFilter", `[{"fromBlock":"0x1","toBlock":"0x9"}]`)
	blocks := newID(t, v2, "eth_newBlockFilter", `[]`)
	pending := newID(t, v2, "eth_newPendingTransactionFilter", `[]`)
	store.head = 3

	assert.Equal(t, resultOf(list(v2Log(2, false), v2Log(3, false))), rpcBody(t, v2, "eth_getFilterChanges", `["`+logs1+`"]`))
	assert.Equal(t, resultOf(list(v1Log(2), v1Log(3))), rpcBody(t, s, "eth_getFilterChanges", `["`+logs2+`"]`))
	assert.Equal(t, resultOf(`[]`), rpcBody(t, v2, "eth_getFilterChanges", `["`+logs1+`"]`))
	assert.Equal(t, resultOf(list(v2Log(1, false), v2Log(2, false), v2Log(3, false))), rpcBody(t, v2, "eth_getFilterLogs", `["`+logs1+`"]`))
	assert.Equal(t, resultOf(list(v1Log(1), v1Log(2), v1Log(3))), rpcBody(t, s, "eth_getFilterLogs", `["`+logs2+`"]`))

	assert.Equal(t, resultOf(list(`"`+testBlockHash(2).Hex()+`"`, `"`+testBlockHash(3).Hex()+`"`)),
		rpcBody(t, v2, "eth_getFilterChanges", `["`+blocks+`"]`))
	assert.Equal(t, resultOf(`[]`), rpcBody(t, v2, "eth_getFilterChanges", `["`+pending+`"]`))
	assert.Equal(t, `{"jsonrpc":"2.0","error":{"code":-32602,"message":"invalid params","data":"filter is not a log filter"},"id":1}`,
		rpcBody(t, v2, "eth_getFilterLogs", `["`+blocks+`"]`))

	assert.Equal(t, resultOf("true"), rpcBody(t, v2, "eth_uninstallFilter", `["`+logs1+`"]`))
	assert.Equal(t, resultOf("false"), rpcBody(t, s, "eth_uninstallFilter", `["`+logs1+`"]`))
}

// A filter that names no last block follows the head from where it began, and
// a range one end of which is the latest block is empty, not refused, while
// the head is below its first block.
func TestV2RangeToLatest(t *testing.T) {
	s, store := newChainLogServer(t, 2)
	v2 := s.V2()
	open := newID(t, v2, "eth_newFilter", `[{}]`)
	latest := newID(t, v2, "eth_newFilter", `[{"fromBlock":"0x1","toBlock":"latest"}]`)
	ahead := newID(t, v2, "eth_newFilter", `[{"fromBlock":"0x4"}]`)
	past := newID(t, v2, "eth_newFilter", `[{"fromBlock":"latest","toBlock":"0x1"}]`)
	filterLogs := func(h http.Handler, id string) string { return rpcBody(t, h, "eth_getFilterLogs", `["`+id+`"]`) }

	assert.Equal(t, resultOf(list(v2Log(2, false))), filterLogs(v2, open))
	assert.Equal(t, resultOf(`[]`), filterLogs(v2, ahead))
	assert.Equal(t, resultOf(`[]`), filterLogs(v2, past))
	assert.Equal(t, resultOf(`[]`), rpcBody(t, v2, "eth_getLogs", `[{"fromBlock":"0x4"}]`))
	assert.Equal(t, resultOf(`[]`), rpcBody(t, v2, "eth_getLogs", `[{"toBlock":"0x1"}]`))

	store.head = 4
	assert.Equal(t, resultOf(list(v2Log(2, false), v2Log(3, false), v2Log(4, false))), filterLogs(v2, open))
	assert.Equal(t, resultOf(list(v2Log(1, false), v2Log(2, false), v2Log(3, false), v2Log(4, false))), filterLogs(v2, latest))
	assert.Equal(t, resultOf(list(v2Log(4, false))), filterLogs(v2, ahead))
	assert.Equal(t, resultOf(list(v1Log(2), v1Log(3), v1Log(4))), filterLogs(s, open))

	// A reorganization may leave the head below the filter's first block.
	store.head = 1
	assert.Equal(t, resultOf(`[]`), filterLogs(v2, open))
}

// The logs of a block that was replaced between the two reads are not
// answered for its hash.
func TestV2LogsOfAReplacedBlock(t *testing.T) {
	s, store := newChainLogServer(t, 3)
	params := `[{"blockHash":"` + testBlockHash(2).Hex() + `"}]`
	assert.Equal(t, resultOf(list(v2Log(2, false))), rpcBody(t, s.V2(), "eth_getLogs", params))
	store.replaced = true
	assert.Equal(t, resultOf(`[]`), rpcBody(t, s.V2(), "eth_getLogs", params))
}

// The logs a reorganization removed are marked.
func TestV2RemovedLog(t *testing.T) {
	s, _ := newChainLogServer(t, 3)
	removed := testLog(2)
	removed.Removed = true
	got, rpcErr := s.handler.encodeLogs(context.WithValue(context.Background(), protocolKey{}, ProtocolV2), []*model.Log{removed}, true)
	require.Nil(t, rpcErr)
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	assert.Equal(t, list(v2Log(2, true)), string(raw))
}

// Every member of the filter object may be null, and the document says so.
func TestV2NullMembers(t *testing.T) {
	s, _ := newChainLogServer(t, 3)
	for method, fields := range map[string][]ParamDescriptor{"eth_getLogs": getLogsFieldsV2(), "eth_newFilter": newFilterFieldsV2()} {
		for _, field := range fields {
			schema, err := json.Marshal(field.schema())
			require.NoError(t, err)
			assert.Contains(t, string(schema), `{"type":"null"}`, "%s %s", method, field.Name)
			assert.NotContains(t, rpcBody(t, s.V2(), method, `[{"`+field.Name+`":null}]`), `"error"`, "%s %s", method, field.Name)
		}
	}
}

func TestV2LogsOfAnEmptyStore(t *testing.T) {
	s, store := newChainLogServer(t, 0)
	store.empty = true
	v2 := s.V2()
	assert.Equal(t, resultOf(`[]`), rpcBody(t, v2, "eth_getLogs", `[{}]`))
	assert.Equal(t, resultOf(`[]`), rpcBody(t, v2, "eth_getLogs", `[{"fromBlock":"0x5"}]`))
	id := newID(t, v2, "eth_newFilter", `[{}]`)
	assert.Equal(t, resultOf(`[]`), rpcBody(t, v2, "eth_getFilterLogs", `["`+id+`"]`))
}

func TestV2LogLimits(t *testing.T) {
	s, _ := newChainLogServer(t, 50000)
	v2 := s.V2()
	limit := func(msg string) string {
		return `{"jsonrpc":"2.0","error":{"code":-32060,"message":"` + msg + `"},"id":1}`
	}
	assert.Equal(t, limit("query exceeds max block range 10000"),
		rpcBody(t, v2, "eth_getLogs", `[{"fromBlock":"earliest"}]`))
	id := newID(t, v2, "eth_newFilter", `[{"fromBlock":"0x1"}]`)
	assert.Equal(t, limit("query exceeds max block range 10000"), rpcBody(t, v2, "eth_getFilterLogs", `["`+id+`"]`))

	rows, _ := newLogLimitServer(2)
	defer rows.Close()
	assert.Equal(t, limit("query returned more than 10000 results"),
		rpcBody(t, rows.V2(), "eth_getLogs", `[{"fromBlock":"0x1","toBlock":"0x2710"}]`))

	s.SetMaxFiltersPerClient(1)
	for _, method := range []string{"eth_newBlockFilter", "eth_newPendingTransactionFilter"} {
		assert.Contains(t, rpcBody(t, v2, method, `[]`), `"code":-32060`, method)
	}
}

func TestV2LogStoreFailuresKeepTheCause(t *testing.T) {
	s, store := newChainLogServer(t, 3)
	v2 := s.V2()
	logs := newID(t, v2, "eth_newFilter", `[{"fromBlock":"0x1"}]`)
	blocks := newID(t, v2, "eth_newBlockFilter", `[]`)
	check := func(method, params, message string) {
		t.Helper()
		body := rpcBody(t, v2, method, params)
		assert.Equal(t, `{"jsonrpc":"2.0","error":{"code":-32603,"message":"`+message+`","data":"internal error"},"id":1}`, body, method)
		assert.NotContains(t, body, privateCause)
	}
	store.fail = true
	check("eth_getLogs", `[{}]`, "failed to get logs")
	check("eth_getLogs", `[{"blockHash":"`+testBlockHash(1).Hex()+`"}]`, "failed to get block")
	check("eth_getFilterLogs", `["`+logs+`"]`, "failed to get logs")
	check("eth_getFilterChanges", `["`+logs+`"]`, "failed to get logs")
	check("eth_getFilterChanges", `["`+blocks+`"]`, "failed to get block hashes")

	store.failHeight = true
	check("eth_getLogs", `[{}]`, "failed to get latest height")
	check("eth_newFilter", `[{}]`, "failed to get latest height")
	check("eth_newBlockFilter", `[]`, "failed to get latest height")
	check("eth_newPendingTransactionFilter", `[]`, "failed to get latest height")
}

// The version 2 document describes these methods, and its smallest params are
// accepted.
func TestV2LogMethodsAreDescribed(t *testing.T) {
	s, _ := newChainLogServer(t, 3)
	var doc struct {
		Methods []readMethod `json:"methods"`
	}
	raw := s.handler.v2.document
	require.Empty(t, checkDocument(raw))
	require.NoError(t, json.Unmarshal(raw, &doc))
	got := map[string]readMethod{}
	for _, m := range doc.Methods {
		got[m.Name] = m
	}
	for _, name := range []string{"eth_getLogs", "eth_newFilter", "eth_newBlockFilter", "eth_newPendingTransactionFilter",
		"eth_uninstallFilter", "eth_getFilterChanges", "eth_getFilterLogs"} {
		m, ok := got[name]
		if !assert.True(t, ok, name) {
			continue
		}
		var params []byte
		if value := smallest(t, m, ""); value != nil {
			var err error
			params, err = json.Marshal(value)
			require.NoError(t, err)
		}
		_, rpcErr := s.handler.dispatch(context.Background(), ProtocolV2, name, params)
		if rpcErr != nil {
			assert.NotContains(t, []int{MethodNotFound, InvalidParams}, rpcErr.Code, "%s: %v", name, rpcErr)
		}
	}
}

// The version 2 descriptions run the handlers that read strictly, in the query
// snapshot.
func TestV2LogDispatchTable(t *testing.T) {
	got := map[string]string{}
	for _, spec := range builtinSpecs() {
		if !slices.Contains(spec.protocols(), ProtocolV2) || !strings.HasPrefix(spec.Name, "eth_") ||
			!strings.Contains(spec.Name, "Filter") && spec.Name != "eth_getLogs" {
			continue
		}
		name := runtime.FuncForPC(reflect.ValueOf(spec.builtin).Pointer()).Name()
		got[spec.Name] = name[strings.LastIndex(name, ".")+1:]
		assert.True(t, spec.usesSnapshot(), spec.Name)
		assert.Empty(t, spec.Scope, spec.Name)
	}
	assert.Equal(t, map[string]string{
		"eth_getLogs":                     "ethGetLogsV2",
		"eth_newFilter":                   "ethNewFilterV2",
		"eth_newBlockFilter":              "ethNewBlockFilter",
		"eth_newPendingTransactionFilter": "ethNewPendingTransactionFilter",
		"eth_uninstallFilter":             "ethUninstallFilterV2",
		"eth_getFilterChanges":            "ethGetFilterChangesV2",
		"eth_getFilterLogs":               "ethGetFilterLogsV2",
	}, got)
}
