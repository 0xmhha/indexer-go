package graphql

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

const (
	splitHeight = 7
	// splitUnknown is an address the store knows nothing about, splitKnown a
	// contract whose creation it has.
	splitUnknown = `"0x0000000000000000000000000000000000000001"`
	splitKnown   = `"0x00000000000000000000000000000000000000c0"`
	// splitHolder holds one of each token of splitTokens.
	splitHolder = `"0x00000000000000000000000000000000000000a1"`
)

// splitTokens are an ERC-20 the store has metadata of, and an ERC-20 and an
// ERC-1155 that only the node describes.
var splitTokens = []common.Address{{19: 0xd0}, {19: 0xd1}, {19: 0xd2}}

// splitMetadata reads a token's metadata from the node.
type splitMetadata struct{ proxy *rpcproxy.Proxy }

func (f splitMetadata) FetchTokenMetadata(ctx context.Context, token common.Address) (*port.TokenMetadata, error) {
	if _, err := f.proxy.Call(ctx, ethereum.CallMsg{To: &token}, nil); err != nil {
		return nil, err
	}
	md := &port.TokenMetadata{Address: token, Standard: port.TokenStandardERC20, Name: "from the node " + token.Hex(), Decimals: 6}
	if token == splitTokens[2] {
		md.Standard = port.TokenStandardERC1155
	}
	return md, nil
}

// splitStore is a store that counts the query snapshots taken and open. With
// enabled false it is the same store without execution snapshots, which is the
// path a query takes without the split.
type splitStore struct {
	*storage.PebbleStorage
	enabled    bool
	failHeight atomic.Bool
	// heightError, when set before the requests, fails the height read.
	heightError error
	open, taken atomic.Int64
}

func (s *splitStore) ExecutionSnapshotsEnabled() bool { return s.enabled }

func (s *splitStore) ReadSnapshot(ctx context.Context, read func(context.Context) error) error {
	s.taken.Add(1)
	s.open.Add(1)
	defer s.open.Add(-1)
	return read(context.WithValue(ctx, inSnapshotKey{}, true))
}

// inSnapshotKey marks the context of a query snapshot.
type inSnapshotKey struct{}

// GetLatestHeight answers a newer height outside a snapshot, as a store does
// that published a block after the snapshot was taken.
func (s *splitStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	if s.failHeight.Load() {
		return 0, port.ErrNotFound
	}
	if s.heightError != nil {
		return 0, s.heightError
	}
	height, err := s.PebbleStorage.GetLatestHeight(ctx)
	if s.enabled && ctx.Value(inSnapshotKey{}) == nil {
		height++
	}
	return height, err
}

func newSplitStore(t *testing.T, enabled bool) *splitStore {
	t.Helper()
	pebble, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = pebble.Close() })
	require.NoError(t, pebble.SetLatestHeight(t.Context(), splitHeight))
	require.NoError(t, pebble.SaveContractCreation(t.Context(), &port.ContractCreation{
		ContractAddress: common.HexToAddress(strings.Trim(splitKnown, `"`)), Creator: common.Address{2}, TransactionHash: common.Hash{3}, BlockNumber: 1,
	}))
	tx := &model.Transaction{Hash: common.Hash{4}, From: common.Address{2}, Value: new(big.Int), GasPrice: new(big.Int)}
	receipt := &model.Receipt{TxHash: tx.Hash, Status: 1, BlockNumber: 1}
	for i, token := range splitTokens {
		receipt.Logs = append(receipt.Logs, &model.Log{
			Address: token, Data: common.BigToHash(big.NewInt(int64(i + 1))).Bytes(), BlockNumber: 1, TxHash: tx.Hash, Index: uint(i),
			Topics: []common.Hash{common.HexToHash(port.ERC20TransferTopic), {}, common.HexToHash(strings.Trim(splitHolder, `"`))},
		})
	}
	require.NoError(t, pebble.SetBlock(t.Context(), &model.Block{Number: 1, Transactions: []*model.Transaction{tx}}))
	require.NoError(t, pebble.SetReceipt(t.Context(), receipt))
	require.NoError(t, pebble.SaveTokenMetadata(t.Context(), &port.TokenMetadata{Address: splitTokens[0], Standard: port.TokenStandardERC20, Name: "stored", Decimals: 18}))
	return &splitStore{PebbleStorage: pebble, enabled: enabled}
}

// splitNode is a node that records its requests and how many of them found a
// query snapshot open.
type splitNode struct {
	url    string
	mode   string // "", "refuses" (JSON-RPC errors) or "down" (HTTP 500)
	store  atomic.Pointer[splitStore]
	during atomic.Int64 // requests served while a snapshot was open

	mu    sync.Mutex
	calls []string
	// stall, when set, holds a request until it is closed; entered is closed
	// when the first one arrives.
	stall, entered chan struct{}
	enteredOnce    sync.Once
}

func newSplitNode(t *testing.T, mode string) *splitNode {
	t.Helper()
	n := &splitNode{mode: mode, entered: make(chan struct{})}
	server := httptest.NewServer(n)
	t.Cleanup(server.Close)
	n.url = server.URL
	return n
}

func (n *splitNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&request)
	if s := n.store.Load(); s != nil && s.open.Load() > 0 {
		n.during.Add(1)
	}
	n.mu.Lock()
	n.calls = append(n.calls, request.Method+string(request.Params))
	stall := n.stall
	n.mu.Unlock()
	if stall != nil {
		n.enteredOnce.Do(func() { close(n.entered) })
		<-stall
	}
	if n.mode == "down" {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	answer := `"result":"0x10"`
	switch request.Method {
	case "eth_getCode":
		answer = `"result":"0x6001"`
	case "eth_call":
		answer = `"result":"0x0000000000000000000000000000000000000000000000000000000000000020000000000000000000000000000000000000000000000000000000000000000161"`
	case "eth_getTransactionByHash", "eth_getTransactionReceipt":
		answer = `"result":null`
	case "debug_traceTransaction":
		answer = `"result":{"type":"CALL","from":"0x0000000000000000000000000000000000000001","to":"0x0000000000000000000000000000000000000002","value":"0x1"}`
	}
	// The balance and the nonce name the address asked about.
	if request.Method == "eth_getBalance" || request.Method == "eth_getTransactionCount" {
		var params []string
		if json.Unmarshal(request.Params, &params) == nil && len(params) > 0 {
			answer = fmt.Sprintf(`"result":"0x1%s"`, params[0][len(params[0])-2:])
		}
	}
	if n.mode == "refuses" {
		answer = `"error":{"code":3,"message":"execution reverted"}`
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,%s}`, request.ID, answer)
}

func (n *splitNode) requests() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.calls)
}

func splitHandler(t *testing.T, node *splitNode, enabled bool, limits Limits) (*Handler, *splitStore) {
	t.Helper()
	client, err := rpc.DialContext(context.Background(), node.url)
	require.NoError(t, err)
	t.Cleanup(client.Close)
	store := newSplitStore(t, enabled)
	config := rpcproxy.DefaultConfig()
	config.CircuitBreaker.MaxFailures = 1 << 30
	config.RateLimit.RequestsPerSecond, config.RateLimit.BurstSize = 1<<20, 1<<20
	proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, store, config, zap.NewNop())
	t.Cleanup(func() { _ = proxy.Stop() })
	store.SetTokenMetadataFetcher(splitMetadata{proxy})
	h, err := NewHandlerWithOptions(store, zap.NewNop(), &HandlerOptions{RPCProxy: proxy, Limits: limits})
	require.NoError(t, err)
	return h, store
}

type splitAnswer struct {
	Data       json.RawMessage   `json:"data"`
	Errors     []json.RawMessage `json:"errors"`
	Extensions json.RawMessage   `json:"extensions"`
}

func splitPost(ctx context.Context, t *testing.T, h *Handler, query string, variables map[string]interface{}) splitAnswer {
	t.Helper()
	return splitSend(ctx, t, h, map[string]interface{}{"query": query, "variables": variables})
}

func splitSend(ctx context.Context, t *testing.T, h *Handler, request map[string]interface{}) splitAnswer {
	t.Helper()
	body, err := json.Marshal(request)
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/graphql", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var answer splitAnswer
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &answer), rec.Body.String())
	return answer
}

// canonical is the answer without extensions, its errors sorted: graphql-go
// resolves sibling fields in map order.
func (a splitAnswer) canonical() string {
	errs := make([]string, len(a.Errors))
	for i, e := range a.Errors {
		errs[i] = string(e)
	}
	slices.Sort(errs)
	return string(a.Data) + "\n" + strings.Join(errs, "\n")
}

// splitNodeSelections are selections that reach the node.
var splitNodeSelections = []string{
	"contractCall(address: " + splitUnknown + `, method: "name", abi: ` + nodeABIArg + ") { rawResult decoded }",
	"transactionStatus(txHash: " + nodeHashArg + ") { txHash status confirmations }",
	"internalTransactionsRPC(txHash: " + nodeHashArg + ") { totalCount internalTransactions { from value } }",
	"liveBalance(address: " + splitUnknown + ") { address balance blockNumber }",
	"addressOverview(address: " + splitUnknown + ") { isContract currentBalance nonce balance }",
	"tokenBalances(address: " + splitHolder + ") { address name tokenType balance decimals }",
}

func TestNodeCallsHoldNoSnapshot(t *testing.T) {
	documents := []string{}
	for _, s := range splitNodeSelections {
		documents = append(documents,
			"{ x: "+s+" }",
			"{ latestHeight x: "+s+" }",
			"query Q { ...F } fragment F on Query { latestHeight ... on Query { x: "+s+" } }")
	}
	documents = append(documents, "{ latestHeight "+aliased(splitNodeSelections)+" }")
	for _, document := range documents {
		node := newSplitNode(t, "")
		h, store := splitHandler(t, node, true, Limits{})
		node.store.Store(store)
		answer := splitPost(t.Context(), t, h, document, nil)
		assert.Empty(t, answer.Errors, document)
		assert.NotEmpty(t, node.requests(), document)
		assert.Zero(t, node.during.Load(), "node asked with a snapshot open: %s", document)
	}
}

func aliased(selections []string) string {
	parts := make([]string, len(selections))
	for i, s := range selections {
		parts[i] = fmt.Sprintf("a%d: %s", i, s)
	}
	return strings.Join(parts, " ")
}

func TestSplitAnswerSnapshotHeight(t *testing.T) {
	node := newSplitNode(t, "")
	h, store := splitHandler(t, node, true, Limits{})
	for _, c := range []struct {
		document   string
		extensions string
		snapshots  int64
	}{
		{"{ latestHeight }", "", 1},
		{"{ addressOverview(address: " + splitUnknown + ") { balance } }", "", 1},
		{"{ " + nodeFields[3] + " }", "", 0},
		{"{ ...F } fragment F on Query { " + nodeFields[1] + " " + nodeFields[3] + " }", "", 0},
		{"{ latestHeight " + nodeFields[3] + " }", `{"snapshot":{"height":"7"}}`, 1},
		{"{ addressOverview(address: " + splitUnknown + ") { ... on AddressOverview { nonce } } }", `{"snapshot":{"height":"7"}}`, 1},
	} {
		before := store.taken.Load()
		answer := splitPost(t.Context(), t, h, c.document, nil)
		assert.Empty(t, answer.Errors, c.document)
		assert.Equal(t, c.extensions, string(answer.Extensions), c.document)
		assert.Equal(t, c.snapshots, store.taken.Load()-before, c.document)
	}
}

// splitDocument generates a document: root selections, some reaching the node
// and some not, some failing, under aliases, fragments and directives.
func splitDocument(r *rand.Rand) string {
	selections := append(slices.Clone(splitNodeSelections),
		"contractCall(address: "+splitUnknown+`, method: "missing", abi: `+nodeABIArg+") { rawResult }",
		"contractCall(address: "+splitUnknown+`, method: "symbol") { rawResult }`, // reads the store: not verified
		"liveBalance(address: "+splitUnknown+`, blockNumber: "x") { balance }`,
		"addressOverview(address: "+splitKnown+") { isContract currentBalance }",
		"tokenBalances(address: "+splitHolder+`, tokenType: "ERC20") { address name }`,
		"tokenBalances(address: "+splitHolder+`, tokenType: "ERC1155") { address name }`,
		"tokenBalances(address: "+splitUnknown+") { address }",
		"addressOverview(address: "+splitUnknown+") { ...O nonce @include(if: $yes) again: nonce }",
		"addressOverview(address: "+splitUnknown+") { address balance }",
		"latestHeight",
		`block(number: "1") { number }`,
		`block(number: "nope") { number }`,
		"__typename",
	)
	var fields, fragments []string
	for i := range 1 + r.IntN(5) {
		s := selections[r.IntN(len(selections))]
		field := fmt.Sprintf("f%d: %s", i, s)
		switch r.IntN(7) {
		case 0:
			field = "... on Query { " + field + " }"
		case 1:
			field = "... @include(if: $yes) { " + field + " }"
		case 2:
			field = "... @skip(if: $yes) { " + field + " }"
		case 3:
			fragments = append(fragments, fmt.Sprintf("fragment F%d on Query { %s }", i, field))
			field = fmt.Sprintf("...F%d", i)
		case 4:
			fragments = append(fragments, fmt.Sprintf("fragment F%d on Query { %s }", i, field))
			field = fmt.Sprintf("...F%d %s ...F%d @skip(if: $yes)", i, field, i)
		case 5: // the same response name twice
			if strings.HasPrefix(s, "addressOverview(address: "+splitUnknown) {
				field += fmt.Sprintf(" ... on Query { f%d: addressOverview(address: %s) { isContract currentBalance } }", i, splitUnknown)
			}
		}
		fields = append(fields, field)
	}
	document := "query Q($yes: Boolean!) { " + strings.Join(fields, " ") + " } " + strings.Join(fragments, " ")
	if strings.Contains(document, "...O ") {
		document += " fragment O on AddressOverview { isContract currentBalance }"
	}
	if !strings.Contains(document, "$yes)") {
		document = strings.Replace(document, "query Q($yes: Boolean!)", "query Q", 1)
	}
	return document
}

// TestSplitAnswersAsWithoutTheSplit: generated documents answer the same bytes
// with execution snapshots as without, but for extensions.snapshot.
func TestSplitAnswersAsWithoutTheSplit(t *testing.T) {
	for _, mode := range []string{"", "refuses", "down"} {
		for _, failHeight := range []bool{false, true} {
			t.Run(fmt.Sprintf("node=%q failHeight=%t", mode, failHeight), func(t *testing.T) {
				wantNode, gotNode := newSplitNode(t, mode), newSplitNode(t, mode)
				want, wantStore := splitHandler(t, wantNode, false, Limits{})
				got, gotStore := splitHandler(t, gotNode, true, Limits{})
				gotNode.store.Store(gotStore)
				wantStore.failHeight.Store(failHeight)
				gotStore.failHeight.Store(failHeight)
				r := rand.New(rand.NewPCG(1, 2))
				for i := range 400 {
					document := splitDocument(r)
					var variables map[string]interface{}
					if i%9 != 0 { // else a required variable is missing
						variables = map[string]interface{}{"yes": i%2 == 0}
					}
					expected := splitPost(t.Context(), t, want, document, variables)
					actual := splitPost(t.Context(), t, got, document, variables)
					require.Equal(t, expected.canonical(), actual.canonical(), "%s %v", document, variables)
					require.Empty(t, expected.Extensions)
					if len(actual.Extensions) > 0 {
						require.Equal(t, `{"snapshot":{"height":"7"}}`, string(actual.Extensions), document)
					}
				}
				assert.Zero(t, gotNode.during.Load(), "node asked with a snapshot open")
				assert.LessOrEqual(t, len(gotNode.requests()), len(wantNode.requests()))
			})
		}
	}
}

// TestSplitAsksTheNodeOncePerAddressAndField: two overviews of one address ask
// for each value once, also when the node refuses and nothing is cached.
func TestSplitAsksTheNodeOncePerAddressAndField(t *testing.T) {
	node := newSplitNode(t, "refuses")
	h, _ := splitHandler(t, node, true, Limits{})
	overview := "addressOverview(address: " + splitUnknown + ") { nonce again: nonce currentBalance isContract }"
	answer := splitPost(t.Context(), t, h, "{ a: "+overview+" b: "+overview+" }", nil)
	assert.Empty(t, answer.Errors)
	const want = `{"again":null,"currentBalance":null,"isContract":false,"nonce":null}`
	assert.JSONEq(t, `{"a":`+want+`,"b":`+want+`}`, string(answer.Data))
	assert.Len(t, node.requests(), 3, "%v", node.requests())
}

// TestSplitDescribesTokensAfterTheSnapshot: the type filter counts what the
// node says of a token, the node is asked only about tokens without stored
// metadata, and what it said is not stored.
func TestSplitDescribesTokensAfterTheSnapshot(t *testing.T) {
	node := newSplitNode(t, "")
	h, store := splitHandler(t, node, true, Limits{})
	node.store.Store(store)
	balances := "tokenBalances(address: " + splitHolder
	answer := splitPost(t.Context(), t, h, "{ all: "+balances+") { name balance } erc20: "+balances+`, tokenType: "ERC20") { name } `+
		"erc1155: "+balances+`, tokenType: "ERC1155") { name } }`, nil)
	assert.Empty(t, answer.Errors)
	first, second := splitTokens[1].Hex(), splitTokens[2].Hex()
	assert.JSONEq(t, `{
		"all": [{"name": "stored", "balance": "1"}, {"name": "from the node `+first+`", "balance": "2"}, {"name": "from the node `+second+`", "balance": "3"}],
		"erc20": [{"name": "stored"}, {"name": "from the node `+first+`"}],
		"erc1155": [{"name": "from the node `+second+`"}]
	}`, string(answer.Data))
	assert.JSONEq(t, `{"snapshot":{"height":"7"}}`, string(answer.Extensions))
	assert.Len(t, node.requests(), 2, "each unknown token once: %v", node.requests())
	assert.Zero(t, node.during.Load(), "node asked with a snapshot open")
	_, err := store.GetTokenMetadata(t.Context(), splitTokens[1])
	assert.ErrorIs(t, err, port.ErrNotFound)
}

// TestDescribeLaterStopsWithTheRequest: once the request ended no further
// token is described.
func TestDescribeLaterStopsWithTheRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, later := port.WithLaterTokens(ctx)
	described := 0
	balances := make([]port.TokenBalance, len(splitTokens))
	for i, token := range splitTokens {
		balances[i].ContractAddress = token
		later.Add(token, func(context.Context, *port.TokenBalance) { described++; cancel() })
	}
	describeLater(ctx, balances, later, "")
	assert.Equal(t, 1, described)
}

// TestSplitRefusedTokenBalances: a refused argument answers the same error with
// the split as without, and asks nothing.
func TestSplitRefusedTokenBalances(t *testing.T) {
	const document = `{ latestHeight tokenBalances(address: "nope") { address } }`
	want, _ := splitHandler(t, newSplitNode(t, ""), false, Limits{})
	node := newSplitNode(t, "")
	got, _ := splitHandler(t, node, true, Limits{})
	expected := splitPost(t.Context(), t, want, document, nil)
	require.Len(t, expected.Errors, 1)
	assert.Equal(t, expected.canonical(), splitPost(t.Context(), t, got, document, nil).canonical())
	assert.Empty(t, node.requests())
}

// TestSplitTimeLimitAndClientLeaving: one limit covers both parts, and a
// request that ends leaves no snapshot open and asks the node no further.
func TestSplitTimeLimitAndClientLeaving(t *testing.T) {
	documents := map[string]string{
		"root field": "{ latestHeight " + nodeFields[3] + " }",
		"overview":   "{ addressOverview(address: " + splitUnknown + ") { balance currentBalance nonce } }",
		"node only":  "{ " + nodeFields[3] + " }",
	}
	for name, document := range documents {
		t.Run("limit in the node part/"+name, func(t *testing.T) {
			node := newSplitNode(t, "")
			node.stall = make(chan struct{})
			h, store := splitHandler(t, node, true, Limits{MaxExecutionTime: shortLimit})
			t.Cleanup(func() { close(node.stall) }) // before the node's server closes
			rr := post(t.Context(), h, document)
			assert.JSONEq(t, timeoutBody, rr.Body.String())
			assert.Zero(t, store.open.Load())
		})
		t.Run("client leaves in the node part/"+name, func(t *testing.T) {
			node := newSplitNode(t, "")
			node.stall = make(chan struct{})
			h, store := splitHandler(t, node, true, Limits{MaxExecutionTime: time.Hour})
			t.Cleanup(func() { close(node.stall) })
			ctx, cancel := context.WithCancel(t.Context())
			go func() {
				select {
				case <-node.entered:
				case <-time.After(giveUp):
				}
				cancel()
			}()
			answer := splitPost(ctx, t, h, document, nil)
			require.Len(t, answer.Errors, 1)
			assert.Contains(t, string(answer.Errors[0]), context.Canceled.Error())
			assert.Equal(t, "null", string(answer.Data))
			assert.Zero(t, store.open.Load())
			assert.Len(t, node.requests(), 1, "%v", node.requests())
		})
	}
	t.Run("limit in the database part", func(t *testing.T) {
		node := newSplitNode(t, "")
		stalling := &stallingSplitStore{stallingStore: newStallingStore("height")}
		client, err := rpc.DialContext(context.Background(), node.url)
		require.NoError(t, err)
		t.Cleanup(client.Close)
		proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, newSplitStore(t, true), nil, zap.NewNop())
		t.Cleanup(func() { _ = proxy.Stop() })
		h, err := NewHandlerWithOptions(stalling, zap.NewNop(), &HandlerOptions{RPCProxy: proxy, Limits: Limits{MaxExecutionTime: shortLimit}})
		require.NoError(t, err)
		rr := post(t.Context(), h, "{ latestHeight "+nodeFields[3]+" }")
		assert.JSONEq(t, timeoutBody, rr.Body.String())
		assert.Empty(t, node.requests())
	})
}

type stallingSplitStore struct{ *stallingStore }

func (s *stallingSplitStore) ExecutionSnapshotsEnabled() bool { return true }

// TestSplitRefusedSnapshotAsksNothing: a snapshot that cannot be taken is the
// answer of the whole query.
func TestSplitRefusedSnapshotAsksNothing(t *testing.T) {
	node := newSplitNode(t, "")
	refusing := &refusingSplitStore{splitStore: newSplitStore(t, true)}
	client, err := rpc.DialContext(context.Background(), node.url)
	require.NoError(t, err)
	t.Cleanup(client.Close)
	proxy := rpcproxy.NewProxy(ethclient.NewClient(client), client, refusing, nil, zap.NewNop())
	t.Cleanup(func() { _ = proxy.Stop() })
	h, err := NewHandlerWithOptions(refusing, zap.NewNop(), &HandlerOptions{RPCProxy: proxy})
	require.NoError(t, err)
	answer := splitPost(t.Context(), t, h, "{ latestHeight "+nodeFields[3]+" }", nil)
	require.Len(t, answer.Errors, 1)
	assert.Contains(t, string(answer.Errors[0]), "rewind")
	assert.Empty(t, node.requests())
}

type refusingSplitStore struct{ *splitStore }

func (s *refusingSplitStore) ReadSnapshot(context.Context, func(context.Context) error) error {
	return errors.Join(port.ErrExecutionRewinding)
}

// TestSplitConcurrentRequests is for the race detector.
func TestSplitConcurrentRequests(t *testing.T) {
	node := newSplitNode(t, "")
	h, store := splitHandler(t, node, true, Limits{MaxExecutionTime: time.Minute})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			answer := splitPost(t.Context(), t, h, "{ latestHeight "+aliased(splitNodeSelections)+" }", nil)
			assert.Empty(t, answer.Errors)
		})
	}
	wg.Wait()
	assert.Zero(t, store.open.Load())
}

func TestSplitKeepsAddressesApart(t *testing.T) {
	node := newSplitNode(t, "")
	h, _ := splitHandler(t, node, true, Limits{})
	answer := splitPost(t.Context(), t, h, "{ a: addressOverview(address: "+splitUnknown+") { currentBalance nonce } "+
		"b: addressOverview(address: "+splitKnown+") { currentBalance nonce } }", nil)
	assert.Empty(t, answer.Errors)
	// 0x101 and 0x1c0, as the node answers the two addresses.
	assert.JSONEq(t, `{"a":{"currentBalance":"257","nonce":"257"},"b":{"currentBalance":"448","nonce":"448"}}`, string(answer.Data))
}

// TestSplitWithoutProxy: no field asks the node, so no answer is split.
func TestSplitWithoutProxy(t *testing.T) {
	h, err := NewHandlerWithOptions(newSplitStore(t, true), zap.NewNop(), nil)
	require.NoError(t, err)
	answer := splitPost(t.Context(), t, h, "{ addressOverview(address: "+splitUnknown+") { currentBalance nonce isContract } }", nil)
	assert.Empty(t, answer.Errors)
	assert.Empty(t, answer.Extensions)

	answer = splitPost(t.Context(), t, h, "{ tokenBalances(address: "+splitHolder+") { address } }", nil)
	assert.Empty(t, answer.Errors)
	assert.Empty(t, answer.Extensions)
	assert.Equal(t, len(splitTokens), strings.Count(string(answer.Data), "address"))
}

// TestSplitFailedDatabasePartAsksNothing: a database field that may not be
// null fails the whole answer, so the node part does not run.
func TestSplitFailedDatabasePartAsksNothing(t *testing.T) {
	node := newSplitNode(t, "")
	h, _ := splitHandler(t, node, true, Limits{})
	answer := splitPost(t.Context(), t, h, `{ blocksByTimeRange(fromTime: "x", toTime: "y") { totalCount } `+nodeFields[3]+" }", nil)
	require.Len(t, answer.Errors, 1)
	assert.Contains(t, string(answer.Errors[0]), "fromTime")
	assert.Equal(t, "null", string(answer.Data))
	assert.Empty(t, node.requests())
}

// TestSplitByTheNamedOperation: the operation the request names decides.
func TestSplitByTheNamedOperation(t *testing.T) {
	node := newSplitNode(t, "")
	h, store := splitHandler(t, node, true, Limits{})
	node.store.Store(store)
	answer := splitSend(t.Context(), t, h, map[string]interface{}{
		"query":         "query A { latestHeight } query B { " + nodeFields[3] + " }",
		"operationName": "B",
	})
	assert.Empty(t, answer.Errors)
	assert.Zero(t, store.taken.Load())
	assert.Zero(t, node.during.Load())
}

// TestSplitLogsAFailedHeightRead: the answer leaves the height out either way;
// only a failure other than "no block yet" is logged.
func TestSplitLogsAFailedHeightRead(t *testing.T) {
	for _, c := range []struct {
		name   string
		err    error
		logged int
	}{
		{"no block yet", port.ErrNotFound, 0},
		{"store failure", &port.StoreError{Cause: errors.New("disk")}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, store := splitHandler(t, newSplitNode(t, ""), true, Limits{})
			core, logs := observer.New(zap.WarnLevel)
			h.logger = zap.New(core)
			store.heightError = c.err
			answer := splitPost(t.Context(), t, h, "{ __typename "+nodeFields[3]+" }", nil)
			assert.Empty(t, answer.Errors)
			assert.Empty(t, answer.Extensions)
			assert.Equal(t, c.logged, logs.FilterMessage(msgSnapshotHeightUnread).Len())
			assert.Equal(t, c.logged, logs.Len())
		})
	}
}

// The two ends of a request below are driven directly: a node request the
// proxy starts for an ended request arrives at the node at no known time.

// TestSplitEndedBetweenThePartsRunsNoNodePart: a request that ends after the
// database part does not execute the node part.
func TestSplitEndedBetweenThePartsRunsNoNodePart(t *testing.T) {
	h, _ := splitHandler(t, newSplitNode(t, ""), true, Limits{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	executed := 0
	result, err := h.executeSplit(ctx, &nodeSplit{database: &ast.Document{}, node: &ast.Document{}},
		func(context.Context, *ast.Document) *graphql.Result {
			executed++
			cancel()
			return &graphql.Result{Data: map[string]interface{}{}}
		})
	require.NoError(t, err)
	assert.Equal(t, 1, executed)
	assert.Nil(t, result.Data)
}

// TestSplitLogsTheFailuresItDoesNotAnswer: the failures of a database part
// that is dropped are logged once.
func TestSplitLogsTheFailuresItDoesNotAnswer(t *testing.T) {
	failed := gqlerrors.FormatErrors(&resolverFailure{
		err: &port.StoreError{Cause: errors.New("disk")}, message: "failed to get logs"})
	for _, tt := range []struct {
		name string
		part func(cancel context.CancelFunc, database bool) *graphql.Result
	}{
		{"ended after the database part", func(cancel context.CancelFunc, _ bool) *graphql.Result {
			cancel()
			return &graphql.Result{Data: map[string]interface{}{}, Errors: failed}
		}},
		{"node part without data", func(_ context.CancelFunc, database bool) *graphql.Result {
			if database {
				return &graphql.Result{Data: map[string]interface{}{}, Errors: failed}
			}
			return &graphql.Result{}
		}},
		{"ended after the node part", func(cancel context.CancelFunc, database bool) *graphql.Result {
			if database {
				return &graphql.Result{Data: map[string]interface{}{}, Errors: failed}
			}
			cancel()
			return &graphql.Result{Data: map[string]interface{}{}}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, _ := splitHandler(t, newSplitNode(t, ""), true, Limits{})
			core, logs := observer.New(zap.ErrorLevel)
			h.logger = zap.New(core)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			split := &nodeSplit{database: &ast.Document{}, node: &ast.Document{}}
			_, err := h.executeSplit(ctx, split, func(_ context.Context, doc *ast.Document) *graphql.Result {
				return tt.part(cancel, doc == split.database)
			})
			require.NoError(t, err)
			require.Equal(t, 1, logs.Len())
			assert.Equal(t, "failed to get logs", logs.All()[0].ContextMap()["failure"])
		})
	}
}

// TestSplitEndedRequestAsksNoFurtherValue: once the request ends, the values
// still deferred are not asked for.
func TestSplitEndedRequestAsksNoFurtherValue(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	asked := 0
	reads := &nodeReads{}
	for _, name := range []string{"a", "b"} {
		reads.pending = append(reads.pending, pendingRead{path: []interface{}{name}, value: deferredValue{
			read: nodeRead{field: name},
			ask: func(context.Context) interface{} {
				asked++
				cancel()
				return nil
			},
		}})
	}
	reads.fill(ctx, map[string]interface{}{})
	assert.Equal(t, 1, asked)
}

// TestSplitResolversCollectConcurrently is for the race detector: graphql-go
// leaves the resolvers of an ended request running beside each other.
func TestSplitResolversCollectConcurrently(t *testing.T) {
	const resolvers = 8
	reads := &nodeReads{}
	ctx := context.WithValue(t.Context(), nodeReadsKey{}, reads)
	var wg sync.WaitGroup
	for range resolvers {
		wg.Go(func() {
			_, err := resolveDeferrable(graphql.ResolveParams{
				Source:  map[string]interface{}{"nonce": deferredValue{}},
				Info:    graphql.ResolveInfo{FieldName: "nonce", Path: &graphql.ResponsePath{Key: "nonce"}},
				Context: ctx,
			})
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	assert.Len(t, reads.pending, resolvers)
}
