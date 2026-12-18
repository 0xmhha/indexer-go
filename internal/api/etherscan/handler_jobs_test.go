package etherscan

import (
	"context"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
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

// jobsAddress returns a distinct valid contract address per index.
func jobsAddress(i int) string {
	return common.BigToAddress(big.NewInt(int64(i) + 1)).Hex()
}

// submitVerify posts a verification for jobsAddress(0) unless addr is given.
func submitVerify(h *Handler, addr ...string) *httptest.ResponseRecorder {
	target := jobsTestAddress
	if len(addr) > 0 {
		target = addr[0]
	}
	form := url.Values{}
	form.Set("contractaddress", target)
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
		rec := submitVerify(h, jobsAddress(i))
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "1", parseResponse(t, rec).Status)
	}

	rec := submitVerify(h, jobsAddress(maxJobs))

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
		require.Equal(t, http.StatusOK, submitVerify(h, jobsAddress(i)).Code)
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
	require.Equal(t, http.StatusOK, submitVerify(h, jobsAddress(1)).Code)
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

// verifyingVerifier records its calls and returns success.
type verifyingVerifier struct {
	calls    atomic.Int32
	onVerify func()
}

func (v *verifyingVerifier) Verify(context.Context, *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	v.calls.Add(1)
	if v.onVerify != nil {
		v.onVerify()
	}
	return &verifier.VerificationResult{Success: true, ABI: "[]"}, nil
}

func (v *verifyingVerifier) GetDeployedBytecode(context.Context, common.Address) (string, error) {
	return "", nil
}
func (v *verifyingVerifier) CompareBytecode(_, _, _ string) (bool, error) { return false, nil }
func (v *verifyingVerifier) Close() error                                 { return nil }

func storedVerification(addr string) *port.ContractVerification {
	return &port.ContractVerification{
		Address:    common.HexToAddress(addr),
		IsVerified: true,
		Name:       "Original",
		SourceCode: "contract Original {}",
		ABI:        "[]",
	}
}

func TestVerifySourceCodeRefusesVerifiedContract(t *testing.T) {
	stor := newMockStorage()
	original := storedVerification(jobsTestAddress)
	stor.verifications[original.Address] = original
	vv := &verifyingVerifier{}
	h := newTestHandler(stor, vv)
	t.Cleanup(h.Close)

	rec := submitVerify(h)

	resp := parseResponse(t, rec)
	assert.Equal(t, "0", resp.Status)
	assert.Equal(t, msgAlreadyVerified, resp.Result)
	assert.Zero(t, vv.calls.Load(), "a verified contract is not compiled again")
	h.jobsMu.RLock()
	assert.Empty(t, h.jobs, "a refused request leaves no job behind")
	h.jobsMu.RUnlock()
	assert.Same(t, original, stor.verifications[original.Address], "the stored record is unchanged")
}

func TestVerifySourceCodeRefusesSecondPendingJobForAddress(t *testing.T) {
	gv := newGatedVerifier(2)
	h := newHandlerWithLimits(newMockStorage(), gv, zap.NewNop(), 4, 2)
	t.Cleanup(h.Close)
	t.Cleanup(func() { close(gv.gate) })

	require.Equal(t, "1", parseResponse(t, submitVerify(h)).Status)

	rec := submitVerify(h)

	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, parseResponse(t, rec).Result, msgAlreadyPending)
	// A different address is still admitted.
	assert.Equal(t, http.StatusOK, submitVerify(h, jobsAddress(5)).Code)
}

func TestVerifySourceCodeRechecksBeforeStoring(t *testing.T) {
	stor := newMockStorage()
	other := storedVerification(jobsTestAddress)
	vv := &verifyingVerifier{onVerify: func() {
		// Another writer verifies the contract while this job compiles.
		stor.mu.Lock()
		stor.verifications[other.Address] = other
		stor.mu.Unlock()
	}}
	h := newTestHandler(stor, vv)
	t.Cleanup(h.Close)

	guid := parseResponse(t, submitVerify(h)).Result.(string)

	require.Eventually(t, func() bool {
		return parseResponse(t, checkStatus(h, guid)).Message == "Fail - Unable to verify"
	}, jobsTestWait, time.Millisecond)
	stor.mu.Lock()
	defer stor.mu.Unlock()
	assert.Same(t, other, stor.verifications[other.Address], "the earlier record is not overwritten")
}

func TestFinishedJobsAreCapped(t *testing.T) {
	const retained = 5
	vv := &verifyingVerifier{}
	h := newHandlerWithLimits(newMockStorage(), vv, zap.NewNop(), 2, 1)
	h.maxRetained = retained
	t.Cleanup(h.Close)
	var tick atomic.Int64
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.now = func() time.Time { return base.Add(time.Duration(tick.Add(1)) * time.Millisecond) }

	var first string
	for i := 0; i < retained*3; i++ {
		rec := submitVerify(h, jobsAddress(i))
		require.Equal(t, http.StatusOK, rec.Code)
		guid := parseResponse(t, rec).Result.(string)
		if i == 0 {
			first = guid
		}
		require.Eventually(t, func() bool {
			return strings.HasPrefix(parseResponse(t, checkStatus(h, guid)).Message, "Pass")
		}, jobsTestWait, time.Millisecond)
	}

	h.jobsMu.RLock()
	defer h.jobsMu.RUnlock()
	assert.LessOrEqual(t, len(h.jobs), retained)
	assert.NotContains(t, h.jobs, first, "the oldest finished job is evicted first")
}

func TestRetainedCapRefusesWhenOnlyPendingJobsRemain(t *testing.T) {
	gv := newGatedVerifier(4)
	h := newHandlerWithLimits(newMockStorage(), gv, zap.NewNop(), 4, 1)
	h.maxRetained = 2
	t.Cleanup(h.Close)
	t.Cleanup(func() { close(gv.gate) })

	require.Equal(t, http.StatusOK, submitVerify(h, jobsAddress(0)).Code)
	require.Equal(t, http.StatusOK, submitVerify(h, jobsAddress(1)).Code)

	assert.Equal(t, http.StatusTooManyRequests, submitVerify(h, jobsAddress(2)).Code)
}

func TestCloseRacesWithSubmissions(t *testing.T) {
	const submitters = 8
	vv := &verifyingVerifier{}
	h := newHandlerWithLimits(newMockStorage(), vv, zap.NewNop(), 64, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < submitters; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			for j := 0; j < 5; j++ {
				submitVerify(h, jobsAddress(i*10+j))
			}
		}(i)
	}
	close(start)
	h.Close()
	wg.Wait()
	h.Close() // a second Close stays safe

	assert.Equal(t, http.StatusServiceUnavailable, submitVerify(h, jobsAddress(999)).Code)
}
