package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gql "github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// shortLimit is the limit of the tests that reach it: their reads wait for
// the context to end, so it only sets how long they take. It leaves a request
// time to get to the read under -race.
const shortLimit = 200 * time.Millisecond

// giveUp ends a request the limit did not end.
const giveUp = 5 * time.Second

const timeoutBody = `{"data":null,"errors":[{"message":"query exceeded the execution time limit of 200ms","locations":[],"extensions":{"code":"QUERY_TIMEOUT","limit":"200ms"}}]}`

// stallingStore serves one block of one transaction. The read named by stall
// waits for its context to end; entered is closed when it starts. With hold,
// it then waits for hold as well: graphql-go answers whichever comes first,
// the end of the context or the read's error.
type stallingStore struct {
	*bigBlockStore
	stall   string
	entered chan struct{}
	hold    chan struct{}
}

func newStallingStore(stall string) *stallingStore {
	return &stallingStore{bigBlockStore: newBigBlockStore(1), stall: stall, entered: make(chan struct{})}
}

func (s *stallingStore) wait(ctx context.Context, name string) error {
	if s.stall != name {
		return nil
	}
	close(s.entered)
	<-ctx.Done()
	if s.hold != nil {
		<-s.hold
	}
	return &port.StoreError{Cause: ctx.Err()}
}

func (s *stallingStore) GetLatestHeight(ctx context.Context) (uint64, error) {
	return 1, s.wait(ctx, "height")
}

func (s *stallingStore) GetBlock(ctx context.Context, n uint64) (*model.Block, error) {
	if err := s.wait(ctx, "block"); err != nil {
		return nil, err
	}
	return s.bigBlockStore.GetBlock(ctx, n)
}

func (s *stallingStore) GetBlocks(ctx context.Context, from, to uint64) ([]*model.Block, error) {
	if err := s.wait(ctx, "block"); err != nil {
		return nil, err
	}
	return s.bigBlockStore.GetBlocks(ctx, from, to)
}

func (s *stallingStore) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	if err := s.wait(ctx, "receipts"); err != nil {
		return nil, err
	}
	return s.bigBlockStore.GetReceipts(ctx, hashes)
}

func (s *stallingStore) ReadSnapshot(ctx context.Context, read func(context.Context) error) error {
	if err := s.wait(ctx, "snapshot"); err != nil {
		return err
	}
	return read(ctx)
}

func timeoutHandler(t *testing.T, store port.QueryStore, limit time.Duration) (*Handler, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zap.WarnLevel)
	h, err := NewHandlerWithOptions(store, zap.New(core), &HandlerOptions{Limits: Limits{MaxExecutionTime: limit}})
	require.NoError(t, err)
	return h, logs
}

func post(ctx context.Context, h *Handler, query string) *httptest.ResponseRecorder {
	ctx, cancel := context.WithTimeout(ctx, giveUp) // so that a missing limit fails instead of hanging
	defer cancel()
	body, _ := json.Marshal(map[string]string{"query": query})
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/graphql", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestExecutionTimeLimit(t *testing.T) {
	for _, c := range []struct{ name, stall, query string }{
		{"first field", "height", `{ latestHeight }`},
		{"nested thunk", "receipts", `{ block(number: "1") { number transactions { receipt { status } } } }`},
		{"waiting for the snapshot", "snapshot", `{ latestHeight }`},
		// The field leaves out a block it cannot read and reports no error.
		{"partial data without an error", "block", `{ blocksRange(startNumber: "1", endNumber: "1") { count } }`},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := newStallingStore(c.stall)
			h, logs := timeoutHandler(t, store, shortLimit)
			rr := post(t.Context(), h, c.query)
			select { // graphql-go may answer before its resolver reached the read
			case <-store.entered:
			case <-time.After(giveUp):
				t.Fatal("the stalled read was not reached")
			}
			assert.Equal(t, http.StatusOK, rr.Code)
			assert.JSONEq(t, timeoutBody, rr.Body.String())
			lines := logs.FilterMessage(msgQueryTimedOut).All()
			require.Len(t, lines, 1)
			assert.Equal(t, zap.WarnLevel, lines[0].Level)
			assert.Equal(t, map[string]interface{}{"limit": shortLimit}, lines[0].ContextMap())
		})
	}
}

// TestExecutionTimeLimitAnswersWithoutTheResolver: the client is answered at
// the limit although a resolver does not watch its context.
func TestExecutionTimeLimitAnswersWithoutTheResolver(t *testing.T) {
	release, done := make(chan struct{}), make(chan struct{})
	b := NewSchemaBuilder(&mockStorage{}, zap.NewNop()).WithCoreQueries()
	b.queries["stuck"] = &gql.Field{Type: gql.Boolean, Resolve: func(gql.ResolveParams) (interface{}, error) {
		defer close(done)
		<-release
		return true, nil
	}}
	schema, err := b.Build()
	require.NoError(t, err)
	h := &Handler{schema: schema, logger: zap.NewNop(), limits: Limits{MaxExecutionTime: shortLimit}}
	assert.JSONEq(t, timeoutBody, post(t.Context(), h, `{ stuck }`).Body.String())
	close(release)
	<-done
}

// TestExecutionTimeLimitIsNotTheEndOfTheRequest: a request whose client left,
// or whose own deadline ended first, is not reported as the limit.
func TestExecutionTimeLimitIsNotTheEndOfTheRequest(t *testing.T) {
	t.Run("client left", func(t *testing.T) {
		store := newStallingStore("height")
		store.hold = make(chan struct{})
		defer close(store.hold)
		h, logs := timeoutHandler(t, store, time.Hour)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { <-store.entered; cancel() }()
		res := h.Execute(ctx, `{ latestHeight }`, nil)
		require.Len(t, res.Errors, 1)
		assert.Equal(t, context.Canceled.Error(), res.Errors[0].Message)
		assert.Nil(t, res.Errors[0].Extensions)
		assert.Empty(t, logs.FilterMessage(msgQueryTimedOut).All())
	})
	t.Run("own deadline", func(t *testing.T) {
		store := newStallingStore("height")
		store.hold = make(chan struct{})
		defer close(store.hold)
		h, logs := timeoutHandler(t, store, time.Hour)
		ctx, cancel := context.WithTimeout(t.Context(), shortLimit)
		defer cancel()
		res := h.Execute(ctx, `{ latestHeight }`, nil)
		require.Len(t, res.Errors, 1)
		assert.Equal(t, context.DeadlineExceeded.Error(), res.Errors[0].Message)
		assert.Nil(t, res.Errors[0].Extensions)
		assert.Empty(t, logs.FilterMessage(msgQueryTimedOut).All())
	})
}

// TestExecutionTimeLimitNotReached: a query within the limit, and any query
// with the limit off, answers as before, byte for byte.
func TestExecutionTimeLimitNotReached(t *testing.T) {
	const query = `{ latestHeight block(number: "1") { number transactions { receipt { status } } } }`
	store := newStallingStore("")
	unbounded, _ := timeoutHandler(t, store, 0)
	bounded, logs := timeoutHandler(t, store, time.Hour)
	want := post(t.Context(), unbounded, query).Body.String()
	require.NotContains(t, want, `"errors"`)
	assert.Equal(t, want, post(t.Context(), bounded, query).Body.String())
	assert.Empty(t, logs.All())
}

// TestExecutionTimeLimitOnlyBindsQueries: a mutation keeps the request's
// context.
func TestExecutionTimeLimitOnlyBindsQueries(t *testing.T) {
	deadline := func(p gql.ResolveParams) (interface{}, error) {
		if _, ok := p.Context.Deadline(); ok {
			return nil, errors.New("deadline")
		}
		return true, nil
	}
	b := NewSchemaBuilder(&mockStorage{}, zap.NewNop()).WithCoreQueries()
	b.mutations["probe"] = &gql.Field{Type: gql.Boolean, Resolve: deadline}
	b.queries["probe"] = &gql.Field{Type: gql.Boolean, Resolve: deadline}
	schema, err := b.Build()
	require.NoError(t, err)
	h := &Handler{schema: schema, logger: zap.NewNop(), limits: Limits{MaxExecutionTime: time.Hour}}
	require.Empty(t, h.Execute(t.Context(), `mutation { probe }`, nil).Errors)
	require.NotEmpty(t, h.Execute(t.Context(), `query { probe }`, nil).Errors, "a query runs with the limit")
}

// lateSnapshots closes its snapshot only after the limit.
type lateSnapshots struct{ *mockStorage }

func (lateSnapshots) ReadSnapshot(ctx context.Context, read func(context.Context) error) error {
	err := read(ctx)
	<-ctx.Done()
	return err
}

// TestExecutionTimeLimitDiscardsALateResult: a result without errors that is
// ready only after the limit is not answered.
func TestExecutionTimeLimitDiscardsALateResult(t *testing.T) {
	h, _ := timeoutHandler(t, lateSnapshots{&mockStorage{latestHeight: 1}}, shortLimit)
	assert.JSONEq(t, timeoutBody, post(t.Context(), h, `{ latestHeight }`).Body.String())
}
