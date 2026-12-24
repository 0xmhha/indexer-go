package rest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// fakeExecutor records the last document and variables and answers with
// result.
type fakeExecutor struct {
	document  string
	variables map[string]interface{}
	result    *graphql.Result
}

func (f *fakeExecutor) Execute(_ context.Context, document string, variables map[string]interface{}) *graphql.Result {
	f.document, f.variables = document, variables
	return f.result
}

func serve(h http.Handler, method, target string, header http.Header) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Handle("/v1/*", h)
	req := httptest.NewRequest(method, target, nil)
	for k, vs := range header {
		req.Header[k] = vs
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

const addr = "0x00000000000000000000000000000000000AA001"

func TestPaths(t *testing.T) {
	got := Paths()
	sort.Strings(got)
	assert.Equal(t, []string{
		"addresses/{address}/balance", "addresses/{address}/overview", "addresses/{address}/tokens",
		"addresses/{address}/transactions", "blocks", "stats/miners", "stats/network", "transactions",
	}, got)
}

func TestVariables(t *testing.T) {
	exec := &fakeExecutor{result: &graphql.Result{Data: map[string]interface{}{"x": 1}}}
	h := NewHandler(exec)

	rec := serve(h, "GET", "/v1/blocks?limit=5&offset=10&numberFrom=1&miner="+addr, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, map[string]interface{}{"limit": 5, "offset": 10, "numberFrom": "1", "miner": addr}, exec.variables)
	assert.Contains(t, exec.document, "blocks(")

	rec = serve(h, "GET", "/v1/addresses/"+addr+"/transactions?after=abc", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, map[string]interface{}{"address": addr, "after": "abc"}, exec.variables)

	rec = serve(h, "GET", "/v1/transactions?type=2", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, map[string]interface{}{"type": 2}, exec.variables)
}

func TestBadRequests(t *testing.T) {
	exec := &fakeExecutor{result: &graphql.Result{Data: map[string]interface{}{"x": 1}}}
	h := NewHandler(exec)
	for target, want := range map[string]int{
		"/v1/blocks?limit=0":                                 http.StatusBadRequest,
		"/v1/blocks?limit=101":                               http.StatusBadRequest,
		"/v1/blocks?offset=-1":                               http.StatusBadRequest,
		"/v1/blocks?numberFrom=0x10":                         http.StatusBadRequest,
		"/v1/blocks?miner=nope":                              http.StatusBadRequest,
		"/v1/blocks?after=abc":                               http.StatusOK, // not a parameter of blocks: ignored
		"/v1/transactions?type=x":                            http.StatusBadRequest,
		"/v1/addresses/0x12/balance":                         http.StatusBadRequest,
		"/v1/addresses/" + addr + "/tokens?tokenType=ERC-20": http.StatusBadRequest,
		"/v1/stats/network?fromTime=1":                       http.StatusBadRequest,
		"/v1/nothing":                                        http.StatusNotFound,
		"/v1/addresses/" + addr + "/nothing":                 http.StatusNotFound,
		"/v1/addresses/" + addr:                              http.StatusNotFound,
	} {
		rec := serve(h, "GET", target, nil)
		assert.Equal(t, want, rec.Code, "%s: %s", target, rec.Body.String())
		if want != http.StatusOK {
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"), target)
		}
	}
	rec := serve(h, "POST", "/v1/blocks", nil)
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestCaching(t *testing.T) {
	exec := &fakeExecutor{result: &graphql.Result{Data: map[string]interface{}{"blocks": map[string]interface{}{"totalCount": 3}}}}
	h := NewHandlerWithCache(exec, 0)

	rec := serve(h, "GET", "/v1/blocks", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"data":{"blocks":{"totalCount":3}}}`, rec.Body.String())
	assert.Equal(t, cacheControl, rec.Header().Get("Cache-Control"))
	etag := rec.Header().Get("ETag")
	require.NotEmpty(t, etag)

	rec = serve(h, "GET", "/v1/blocks", http.Header{"If-None-Match": {`"other", ` + etag}})
	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Empty(t, rec.Body.String())

	rec = serve(h, "HEAD", "/v1/blocks", nil)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, rec.Body.String())
	assert.Equal(t, etag, rec.Header().Get("ETag"))

	exec.result = &graphql.Result{Data: map[string]interface{}{"blocks": map[string]interface{}{"totalCount": 4}}}
	rec = serve(h, "GET", "/v1/blocks", http.Header{"If-None-Match": {etag}})
	assert.Equal(t, http.StatusOK, rec.Code, "new data, new ETag")
	assert.NotEqual(t, etag, rec.Header().Get("ETag"))
}

func TestResolverErrors(t *testing.T) {
	failure := gqlerrors.FormatError(errors.New("storage unavailable"))
	exec := &fakeExecutor{result: &graphql.Result{Data: map[string]interface{}{"blocks": nil}, Errors: []gqlerrors.FormattedError{failure}}}
	h := NewHandler(exec)
	rec := serve(h, "GET", "/v1/blocks", nil)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "storage unavailable")
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Empty(t, rec.Header().Get("ETag"))

	// A part of the answer failed: the rest is still served, not cached.
	exec.result = &graphql.Result{Data: map[string]interface{}{"blocks": map[string]interface{}{"totalCount": 1}}, Errors: []gqlerrors.FormattedError{failure}}
	rec = serve(h, "GET", "/v1/blocks", nil)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

// countingExecutor counts executions and holds each until release is
// closed (when set).
type countingExecutor struct {
	runs    atomic.Int64
	release chan struct{}
}

func (c *countingExecutor) Execute(ctx context.Context, _ string, _ map[string]interface{}) *graphql.Result {
	n := c.runs.Add(1)
	if c.release != nil {
		select {
		case <-c.release:
		case <-ctx.Done():
		}
	}
	return &graphql.Result{Data: map[string]interface{}{"run": n}}
}

// TestRequestsShareExecutions (refactoring plan R4-5): requests arriving
// together share one execution, later ones within the TTL are answered
// from the kept response, and after the TTL the path runs again.
func TestRequestsShareExecutions(t *testing.T) {
	// A TTL long enough that a client scheduled late still gets the kept
	// response (run 1) instead of running the path again; expiry is
	// checked below on a handler of its own.
	exec := &countingExecutor{release: make(chan struct{})}
	h := NewHandlerWithCache(exec, 10*time.Second)

	const clients = 100
	var wg sync.WaitGroup
	bodies := make(chan string, clients)
	for range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := serve(h, "GET", "/v1/blocks?limit=10", nil)
			bodies <- rec.Body.String()
		}()
	}
	require.Eventually(t, func() bool { return exec.runs.Load() == 1 }, 5*time.Second, time.Millisecond)
	time.Sleep(20 * time.Millisecond) // let the others join
	close(exec.release)
	wg.Wait()
	close(bodies)
	for b := range bodies {
		assert.JSONEq(t, `{"data":{"run":1}}`, b)
	}
	assert.Equal(t, int64(1), exec.runs.Load())

	// Kept: same path and parameters (in any order or with ignored ones).
	serve(h, "GET", "/v1/blocks?limit=10&unused=1", nil)
	assert.Equal(t, int64(1), exec.runs.Load())
	// Other parameters are another response.
	serve(h, "GET", "/v1/blocks?limit=11", nil)
	assert.Equal(t, int64(2), exec.runs.Load())

	short := &countingExecutor{}
	hs := NewHandlerWithCache(short, 50*time.Millisecond)
	serve(hs, "GET", "/v1/blocks?limit=10", nil)
	time.Sleep(150 * time.Millisecond)
	rec := serve(hs, "GET", "/v1/blocks?limit=10", nil)
	assert.JSONEq(t, `{"data":{"run":2}}`, rec.Body.String(), "expired: runs again")
}

// TestFailuresAreNotKept: a response with errors is executed again by the
// next request.
func TestFailuresAreNotKept(t *testing.T) {
	failure := gqlerrors.FormatError(errors.New("storage unavailable"))
	exec := &fakeExecutor{result: &graphql.Result{Data: map[string]interface{}{"blocks": nil}, Errors: []gqlerrors.FormattedError{failure}}}
	h := NewHandler(exec)
	assert.Equal(t, http.StatusInternalServerError, serve(h, "GET", "/v1/blocks", nil).Code)
	exec.result = &graphql.Result{Data: map[string]interface{}{"blocks": map[string]interface{}{"totalCount": 1}}}
	assert.Equal(t, http.StatusOK, serve(h, "GET", "/v1/blocks", nil).Code)
}

// TestWaitingRequestLeaves: a request whose context ends stops waiting for
// a shared execution, which completes for the others.
func TestWaitingRequestLeaves(t *testing.T) {
	exec := &countingExecutor{release: make(chan struct{})}
	h := NewHandler(exec)
	r := chi.NewRouter()
	r.Handle("/v1/*", h)

	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/blocks", nil).WithContext(ctx))
		first <- rec.Code
	}()
	require.Eventually(t, func() bool { return exec.runs.Load() == 1 }, 5*time.Second, time.Millisecond)
	second := make(chan string, 1)
	go func() { second <- serve(h, "GET", "/v1/blocks", nil).Body.String() }()
	cancel()
	assert.Equal(t, http.StatusInternalServerError, <-first)
	close(exec.release)
	assert.JSONEq(t, `{"data":{"run":1}}`, <-second)
}

// TestOffsetOverCap: an offset above the cap is a 400 before the document
// runs; the cap itself and a cursor are served.
func TestOffsetOverCap(t *testing.T) {
	exec := &fakeExecutor{result: &graphql.Result{Data: map[string]interface{}{"x": 1}}}
	h := NewHandler(exec)
	h.SetMaxOffset(10000)

	for _, target := range []string{
		"/v1/blocks?offset=10001",
		"/v1/transactions?offset=2000000000",
		"/v1/addresses/" + addr + "/transactions?offset=10001",
	} {
		exec.document = ""
		rec := serve(h, "GET", target, nil)
		assert.Equal(t, http.StatusBadRequest, rec.Code, target)
		assert.Contains(t, rec.Body.String(), "offset", target)
		assert.Contains(t, rec.Body.String(), "10000", target)
		assert.Empty(t, exec.document, "the document did not run: "+target)
	}
	for _, target := range []string{
		"/v1/blocks?offset=10000",
		"/v1/blocks",
		"/v1/addresses/" + addr + "/transactions?after=deep-cursor",
	} {
		rec := serve(h, "GET", target, nil)
		assert.Equal(t, http.StatusOK, rec.Code, target)
	}
}

// TestOffsetMessageNamesWhatThePathSupports: only the paths that take after
// suggest it; the others suggest a block range.
func TestOffsetMessageNamesWhatThePathSupports(t *testing.T) {
	exec := &fakeExecutor{result: &graphql.Result{Data: map[string]interface{}{"x": 1}}}
	h := NewHandler(exec)
	h.SetMaxOffset(10000)

	body := serve(h, "GET", "/v1/blocks?offset=10001", nil).Body.String()
	assert.NotContains(t, body, "after")
	assert.Contains(t, body, "numberFrom")

	body = serve(h, "GET", "/v1/transactions?offset=10001", nil).Body.String()
	assert.NotContains(t, body, "after")
	assert.Contains(t, body, "blockNumberFrom")

	body = serve(h, "GET", "/v1/addresses/"+addr+"/transactions?offset=10001", nil).Body.String()
	assert.Contains(t, body, "after")
}

// brokenExecutor panics once released, until repaired.
type brokenExecutor struct {
	release  chan struct{}
	runs     atomic.Int64
	repaired atomic.Bool
}

func (e *brokenExecutor) Execute(context.Context, string, map[string]interface{}) *graphql.Result {
	e.runs.Add(1)
	<-e.release
	if !e.repaired.Load() {
		panic("cause")
	}
	return &graphql.Result{Data: map[string]interface{}{"blocks": 1}}
}

// TestPanicIsAnErrorOfTheRequests: a panic of a shared execution answers
// every request waiting for it with a fixed error, is logged once with its
// stack and is not kept.
func TestPanicIsAnErrorOfTheRequests(t *testing.T) {
	exec := &brokenExecutor{release: make(chan struct{})}
	core, logs := observer.New(zap.ErrorLevel)
	h := NewHandler(exec).WithLogger(zap.New(core))

	const clients = 8
	var wg sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, clients)
	for range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			responses <- serve(h, "GET", "/v1/blocks", nil)
		}()
	}
	require.Eventually(t, func() bool { return exec.runs.Load() == 1 }, 5*time.Second, time.Millisecond)
	time.Sleep(20 * time.Millisecond) // let the others join
	close(exec.release)
	wg.Wait()
	close(responses)
	for rec := range responses {
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.JSONEq(t, `{"error":"internal error"}`, rec.Body.String())
	}
	// A request that joined after the shared execution ended runs and logs its own.
	assert.Equal(t, int(exec.runs.Load()), logs.Len())
	assert.Contains(t, logs.All()[0].ContextMap(), "stack")

	exec.repaired.Store(true)
	assert.Equal(t, http.StatusOK, serve(h, "GET", "/v1/blocks", nil).Code)
}
