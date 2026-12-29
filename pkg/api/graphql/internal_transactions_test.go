package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// frameStore answers the internal transaction queries from canned frames, as a
// store in execution mode does.
type frameStore struct {
	port.QueryStore
	enabled bool
	frames  map[execwire.Hash][]port.ExecutionCall
	failure map[execwire.Hash]error
	queries []port.ExecutionCallQuery
}

// ListABIs is what building the schema reads.
func (s *frameStore) ListABIs(context.Context) ([]common.Address, error) { return nil, nil }

func (s *frameStore) ExecutionSnapshotsEnabled() bool { return s.enabled }

func (s *frameStore) ExecutionCalls(_ context.Context, q port.ExecutionCallQuery) (port.ExecutionCallPage, error) {
	s.queries = append(s.queries, q)
	if err := s.failure[*q.Transaction]; err != nil {
		return port.ExecutionCallPage{}, err
	}
	frames, ok := s.frames[*q.Transaction]
	if !ok {
		return port.ExecutionCallPage{}, port.ErrNotFound
	}
	page := port.ExecutionCallPage{Epoch: 7, Ref: execwire.Ref{Height: 3, Hash: execwire.Hash{9}}, Total: uint32(len(frames))}
	end := min(int(q.After)+int(q.Limit), len(frames))
	page.Frames = frames[q.After:end]
	if end < len(frames) {
		next := uint32(end)
		page.Next = &next
	}
	return page, nil
}

func plainFrames(n int) []port.ExecutionCall {
	frames := make([]port.ExecutionCall, n)
	for i := range frames {
		frames[i] = port.ExecutionCall{CallFrame: execwire.CallFrame{Type: "CALL", To: &execwire.Address{2}, Value: &execwire.Word{31: 1}}, Path: []uint32{uint32(i)}}
	}
	return frames
}

func askFrames(t *testing.T, store *frameStore, query string) (string, map[string]any, []map[string]any) {
	t.Helper()
	h, err := NewHandler(store, zap.NewNop())
	require.NoError(t, err)
	body, err := json.Marshal(map[string]string{"query": query})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	var out struct {
		Data   map[string]any   `json:"data"`
		Errors []map[string]any `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
	return w.Body.String(), out.Data, out.Errors
}

func TestInternalTransactionRows(t *testing.T) {
	tx := common.Hash{1}
	to := execwire.Address{2}
	store := &frameStore{enabled: true, frames: map[execwire.Hash][]port.ExecutionCall{execwire.Hash(tx): {
		{CallFrame: execwire.CallFrame{Type: "STATICCALL", To: &to}, Path: []uint32{0}},
		{CallFrame: execwire.CallFrame{Type: "CREATE", Value: &execwire.Word{31: 5}, Error: "out of gas"}, Path: []uint32{1}, Reverted: true},
		{CallFrame: execwire.CallFrame{Type: "CALL", To: &to, Value: &execwire.Word{31: 6}}, Path: []uint32{1, 0}, Reverted: true, AncestorReverted: true},
	}}}
	_, data, errs := askFrames(t, store, fmt.Sprintf(`{internalTransactions(transactionHash:%q){index depth blockNumber value callValue to target reverted ancestorReverted}}`, tx.Hex()))
	require.Empty(t, errs)
	target, zero := common.Address(to).Hex(), common.Address{}.Hex()
	require.Equal(t, []any{
		map[string]any{"index": float64(0), "depth": float64(1), "blockNumber": "3", "value": "0", "callValue": nil, "to": target, "target": target, "reverted": false, "ancestorReverted": false},
		map[string]any{"index": float64(1), "depth": float64(1), "blockNumber": "3", "value": "5", "callValue": "5", "to": zero, "target": nil, "reverted": true, "ancestorReverted": false},
		map[string]any{"index": float64(2), "depth": float64(2), "blockNumber": "3", "value": "6", "callValue": "6", "to": target, "target": target, "reverted": true, "ancestorReverted": true},
	}, data["internalTransactions"])
}

func TestInternalTransactionFailures(t *testing.T) {
	good, bad := common.Hash{1}, common.Hash{2}
	for name, cause := range map[string]error{
		"damaged row": port.ErrExecutionConflict,
		"missing row": execwire.ErrIncomplete,
		"other":       errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			store := &frameStore{enabled: true,
				frames:  map[execwire.Hash][]port.ExecutionCall{execwire.Hash(good): plainFrames(1)},
				failure: map[execwire.Hash]error{execwire.Hash(bad): cause}}
			for _, field := range []string{"internalTransactions(transactionHash:%q){index}", "internalTransactionsCollected(transactionHash:%q)"} {
				_, data, errs := askFrames(t, store, fmt.Sprintf("{bad:"+field+" good:internalTransactionsCollected(transactionHash:%q)}", bad.Hex(), good.Hex()))
				require.Equal(t, map[string]any{"bad": nil, "good": true}, data, "one failed field leaves the others")
				require.Len(t, errs, 1)
				require.Equal(t, "internal error", errs[0]["message"])
			}
		})
	}
	t.Run("state refusal keeps its text", func(t *testing.T) {
		store := &frameStore{enabled: true, failure: map[execwire.Hash]error{execwire.Hash(bad): port.ErrExecutionRewinding}}
		body, _, _ := askFrames(t, store, fmt.Sprintf("{internalTransactions(transactionHash:%q){index}}", bad.Hex()))
		require.Contains(t, body, port.ErrExecutionRewinding.Error())
	})
}

func TestInternalTransactionsPerRequest(t *testing.T) {
	const perTx = 4096
	tx := common.Hash{1}
	store := &frameStore{enabled: true, frames: map[execwire.Hash][]port.ExecutionCall{execwire.Hash(tx): plainFrames(perTx)}}
	var query strings.Builder
	for _, alias := range []string{"a", "b", "c", "d"} {
		fmt.Fprintf(&query, "%s:internalTransactions(transactionHash:%q){index} ", alias, tx.Hex())
	}
	_, data, errs := askFrames(t, store, "{"+query.String()+"}")
	answered := 0
	for _, rows := range data {
		if rows != nil {
			require.Len(t, rows, perTx)
			answered++
		}
	}
	require.Equal(t, 2, answered)
	require.Len(t, errs, 1, "one error however many fields are past the bound")
	require.Equal(t, "a request reads at most 10000 internal transactions; ask for fewer transactions", errs[0]["message"])
	// Two full transactions of 16 pages, one page to learn that the third
	// does not fit, nothing for the fourth.
	require.Len(t, store.queries, 33)

	// The next request starts over.
	_, data, errs = askFrames(t, store, fmt.Sprintf("{internalTransactions(transactionHash:%q){index}}", tx.Hex()))
	require.Empty(t, errs)
	require.Len(t, data["internalTransactions"], perTx)
}
