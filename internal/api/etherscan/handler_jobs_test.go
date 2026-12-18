package etherscan

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const (
	jobsTestAddress = "0x1234567890abcdef1234567890abcdef12345678"
	jobsTestWait    = 5 * time.Second
	jobsNoEventWait = 50 * time.Millisecond
)

// gatedVerifier blocks every Verify call until gate is closed or ctx ends.
type gatedVerifier struct {
	gate    chan struct{}
	entered chan struct{}
	active  atomic.Int32
	maxSeen atomic.Int32
	ctxDone chan struct{} // receives one value per cancelled call
}

func newGatedVerifier(buffer int) *gatedVerifier {
	return &gatedVerifier{
		gate:    make(chan struct{}),
		entered: make(chan struct{}, buffer),
		ctxDone: make(chan struct{}, buffer),
	}
}

func (g *gatedVerifier) Verify(ctx context.Context, _ *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	cur := g.active.Add(1)
	defer g.active.Add(-1)
	for {
		prev := g.maxSeen.Load()
		if cur <= prev || g.maxSeen.CompareAndSwap(prev, cur) {
			break
		}
	}
	g.entered <- struct{}{}
	select {
	case <-g.gate:
		return &verifier.VerificationResult{Success: true, ABI: "[]"}, nil
	case <-ctx.Done():
		g.ctxDone <- struct{}{}
		return nil, ctx.Err()
	}
}

func (g *gatedVerifier) GetDeployedBytecode(context.Context, common.Address) (string, error) {
	return "", nil
}
func (g *gatedVerifier) CompareBytecode(_, _, _ string) (bool, error) { return false, nil }
func (g *gatedVerifier) Close() error                                 { return nil }

func submitVerify(h *Handler) *httptest.ResponseRecorder {
	form := url.Values{}
	form.Set("contractaddress", jobsTestAddress)
	form.Set("sourceCode", "contract Foo {}")
	form.Set("compilerversion", "v0.8.0")
	req := httptest.NewRequest(http.MethodPost, "/api?module=contract&action=verifysourcecode", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func checkStatus(h *Handler, guid string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api?module=contract&action=checkverifystatus&guid="+guid, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(jobsTestWait):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestVerifyJobsAreBounded(t *testing.T) {
	const maxJobs = 3
	gv := newGatedVerifier(maxJobs)
	h := newHandlerWithLimits(newMockStorage(), gv, zap.NewNop(), maxJobs, 1)
	t.Cleanup(h.Close)
	t.Cleanup(func() { close(gv.gate) }) // runs before Close

	for i := 0; i < maxJobs; i++ {
		rec := submitVerify(h)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "1", parseResponse(t, rec).Status)
	}

	rec := submitVerify(h)

	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	resp := parseResponse(t, rec)
	assert.Equal(t, "0", resp.Status)
	assert.Contains(t, resp.Result, "too many pending verifications")
	h.jobsMu.RLock()
	defer h.jobsMu.RUnlock()
	assert.Len(t, h.jobs, maxJobs, "a refused request leaves no job behind")
}

func TestVerifyWorkersAreBounded(t *testing.T) {
	const (
		maxJobs    = 6
		maxWorkers = 2
	)
	gv := newGatedVerifier(maxJobs)
	h := newHandlerWithLimits(newMockStorage(), gv, zap.NewNop(), maxJobs, maxWorkers)
	t.Cleanup(h.Close)

	for i := 0; i < maxJobs; i++ {
		require.Equal(t, http.StatusOK, submitVerify(h).Code)
	}
	for i := 0; i < maxWorkers; i++ {
		waitSignal(t, gv.entered, "a worker to start")
	}

	select {
	case <-gv.entered:
		t.Fatal("a third verification started while both workers were busy")
	case <-time.After(jobsNoEventWait):
	}

	close(gv.gate)
	for i := 0; i < maxJobs-maxWorkers; i++ {
		waitSignal(t, gv.entered, "a queued job to start")
	}
	assert.LessOrEqual(t, int(gv.maxSeen.Load()), maxWorkers)
}

func TestFinishedJobsExpire(t *testing.T) {
	gv := newGatedVerifier(4)
	close(gv.gate) // verifications finish at once
	h := newHandlerWithLimits(newMockStorage(), gv, zap.NewNop(), 4, 1)
	t.Cleanup(h.Close)
	var clockMu sync.Mutex
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return clock
	}

	guid := parseResponse(t, submitVerify(h)).Result.(string)
	require.Eventually(t, func() bool {
		return parseResponse(t, checkStatus(h, guid)).Message == "Pass - Verified"
	}, jobsTestWait, time.Millisecond)

	clockMu.Lock()
	clock = clock.Add(jobTTL + time.Second)
	clockMu.Unlock()

	resp := parseResponse(t, checkStatus(h, guid))
	assert.Equal(t, "0", resp.Status)
	assert.Contains(t, resp.Result, "Unknown guid")

	// The next submission also sweeps the map.
	require.Equal(t, http.StatusOK, submitVerify(h).Code)
	h.jobsMu.RLock()
	defer h.jobsMu.RUnlock()
	assert.NotContains(t, h.jobs, guid)
}

func TestCloseCancelsRunningVerification(t *testing.T) {
	gv := newGatedVerifier(1)
	h := newHandlerWithLimits(newMockStorage(), gv, zap.NewNop(), 2, 1)

	require.Equal(t, http.StatusOK, submitVerify(h).Code)
	waitSignal(t, gv.entered, "the verification to start")

	closed := make(chan struct{})
	go func() {
		h.Close()
		close(closed)
	}()

	waitSignal(t, closed, "Close to return")
	waitSignal(t, gv.ctxDone, "the verification context to be cancelled")
	assert.Equal(t, http.StatusServiceUnavailable, submitVerify(h).Code, "a closed handler takes no new work")
}
