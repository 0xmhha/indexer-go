package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/constants"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func newQuota(t testing.TB, limits QuotaLimits, clock *fakeClock) *KeyQuota {
	t.Helper()
	q, err := NewKeyQuota(limits, clock.Now)
	require.NoError(t, err)
	return q
}

// take admits and ends one call.
func take(q *KeyQuota, label string) *Refusal {
	release, refused := q.Admit(label)
	if refused == nil {
		release()
	}
	return refused
}

func TestQuotaDefaultsAndBounds(t *testing.T) {
	q, err := NewKeyQuota(QuotaLimits{}, nil)
	require.NoError(t, err)
	require.Equal(t, QuotaLimits{CallsPerMinute: 60, ConcurrentCalls: 2, MaxKeys: 1024}, q.limits)
	_, err = NewKeyQuota(QuotaLimits{CallsPerMinute: constants.MaxMCPCallsPerMinute, ConcurrentCalls: constants.MaxMCPConcurrentCalls}, nil)
	require.NoError(t, err)
	for _, over := range []QuotaLimits{{CallsPerMinute: 601}, {ConcurrentCalls: 9}} {
		_, err = NewKeyQuota(over, nil)
		require.Error(t, err)
	}
}

func TestQuotaRate(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	q := newQuota(t, QuotaLimits{CallsPerMinute: 3}, clock)
	for range 3 {
		require.Nil(t, take(q, "a"))
	}
	refused := take(q, "a")
	require.Equal(t, &Refusal{Limit: LimitCallsPerMinute, Max: 3, RetryAfter: 20 * time.Second}, refused)
	require.Nil(t, take(q, "b"), "another key has its own calls")

	// One call refills every 20s; refused calls take nothing.
	clock.add(20*time.Second - time.Millisecond)
	refused = take(q, "a")
	require.NotNil(t, refused)
	require.Equal(t, 1, refused.seconds())
	clock.add(time.Millisecond)
	require.Nil(t, take(q, "a"))
	require.NotNil(t, take(q, "a"))
	clock.add(time.Hour)
	for range 3 {
		require.Nil(t, take(q, "a"))
	}
	require.NotNil(t, take(q, "a"), "no more than a minute's calls are kept")
}

func TestQuotaConcurrent(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	q := newQuota(t, QuotaLimits{CallsPerMinute: 3, ConcurrentCalls: 2}, clock)
	first, refused := q.Admit("a")
	require.Nil(t, refused)
	_, refused = q.Admit("a")
	require.Nil(t, refused)
	_, refused = q.Admit("a")
	require.Equal(t, &Refusal{Limit: LimitConcurrentCalls, Max: 2, RetryAfter: time.Second}, refused)
	first()
	require.Nil(t, take(q, "a"), "a refused call took no call of the minute")
}

func TestQuotaKeysAreBounded(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	q := newQuota(t, QuotaLimits{CallsPerMinute: 1, ConcurrentCalls: 1, MaxKeys: 2}, clock)
	release, refused := q.Admit("running")
	require.Nil(t, refused)
	require.Nil(t, take(q, "idle"))
	require.Nil(t, take(q, "new"), "the idle key gives its place")
	require.Len(t, q.keys, 2)
	require.Equal(t, q.recent.Len(), len(q.keys))
	_, refused = q.Admit("running")
	require.Equal(t, LimitConcurrentCalls, refused.Limit, "a key with a running call keeps its state")

	other, refused := q.Admit("fresh")
	require.Nil(t, refused)
	_, refused = q.Admit("third")
	require.Equal(t, LimitActiveKeys, refused.Limit)
	require.Len(t, q.keys, 2)
	release()
	other()
	require.Nil(t, take(q, "third"))
}

// The key unused longest gives its place first.
func TestQuotaKeysLeaveByLastUse(t *testing.T) {
	q := newQuota(t, QuotaLimits{MaxKeys: 3}, &fakeClock{now: time.Unix(1000, 0)})
	kept := func(labels ...string) {
		t.Helper()
		got := []string{}
		for label := range q.keys {
			got = append(got, label)
		}
		require.ElementsMatch(t, labels, got)
	}
	for _, label := range []string{"a", "b", "c", "a"} {
		require.Nil(t, take(q, label))
	}
	require.Nil(t, take(q, "d"))
	kept("a", "c", "d")
	require.Nil(t, take(q, "e"))
	kept("a", "d", "e")
}

func TestQuotaUnderLoad(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	q := newQuota(t, QuotaLimits{CallsPerMinute: 600, ConcurrentCalls: 2, MaxKeys: 3}, clock)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		running = map[string]int{}
	)
	for i := range 40 {
		label := []string{"a", "b", "c", "d"}[i%4]
		wg.Add(1)
		go func() {
			defer wg.Done()
			release, refused := q.Admit(label)
			if refused != nil {
				return
			}
			mu.Lock()
			running[label]++
			if running[label] > 2 {
				t.Errorf("%s runs %d calls", label, running[label])
			}
			mu.Unlock()
			mu.Lock()
			running[label]--
			mu.Unlock()
			release()
		}()
	}
	wg.Wait()
	require.LessOrEqual(t, len(q.keys), 3)
}

// The answers of a call over its quota, by method and revision.
func TestQuotaAnswers(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	cfg := fixtureConfig()
	cfg.Quota = newQuota(t, QuotaLimits{CallsPerMinute: 1}, clock)
	s := newServer(t, cfg)
	call := func() *Message { return ParseMessage([]byte(modernBody("tools/call", `"name":"echo"`))) }
	require.Zero(t, s.Handle(context.Background(), testPrincipal, call(), false).Code)
	counted := refusals.WithLabelValues("quota_" + LimitCallsPerMinute)
	before := testutil.ToFloat64(counted)

	var out struct {
		Result struct {
			IsError    bool             `json:"isError"`
			ResultType string           `json:"resultType"`
			Content    []map[string]any `json:"content"`
			Structured map[string]any   `json:"structuredContent"`
		} `json:"result"`
	}
	w, _ := serveHTTP(t, s, post(modernBody("tools/call", `"name":"echo"`), modernHeaders("tools/call", "echo")))
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.True(t, out.Result.IsError)
	require.Equal(t, "complete", out.Result.ResultType)
	require.Equal(t, "quota exceeded: at most 1 calls of one key a minute; retry after 60 seconds", out.Result.Content[0]["text"])
	// Structured content would have to match the output schema of the tool.
	require.Nil(t, out.Result.Structured)

	for _, tc := range []struct{ method, params, name string }{
		{"resources/read", `"uri":"test://doc"`, "test://doc"},
		{"prompts/get", `"name":"explain","arguments":{"tx":"1"}`, "explain"},
	} {
		w, m := serveHTTP(t, s, post(modernBody(tc.method, tc.params), modernHeaders(tc.method, tc.name)))
		require.Equal(t, http.StatusTooManyRequests, w.Code, tc.method)
		require.Equal(t, "60", w.Header().Get("Retry-After"))
		require.Equal(t, 429, errorCode(t, m))
		require.EqualValues(t, 60, m["error"].(map[string]any)["data"].(map[string]any)["retryAfterSeconds"])
	}
	w, m := serveHTTP(t, s, post(`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"uri":"test://doc"}}`, legacyHeaders("2025-11-25")))
	require.Equal(t, http.StatusTooManyRequests, w.Code)
	require.Equal(t, 429, errorCode(t, m))

	require.Equal(t, before+4, testutil.ToFloat64(counted))

	// What reaches no backend is not counted.
	for range 5 {
		w, _ := serveHTTP(t, s, post(modernBody("tools/list", ""), modernHeaders("tools/list", "")))
		require.Equal(t, http.StatusOK, w.Code)
	}
}

// A waiting call of one key does not hold a slot another key could use.
func TestQuotaStandsBeforeTheSlots(t *testing.T) {
	started, ended := make(chan struct{}, 8), make(chan struct{}, 8)
	cfg := fixtureConfig()
	cfg.Tools = append(cfg.Tools, blockTool(started, ended))
	cfg.Limits.MaxConcurrent = 2
	cfg.Quota = newQuota(t, QuotaLimits{ConcurrentCalls: 1}, &fakeClock{now: time.Unix(1000, 0)})
	s := newServer(t, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	block := func(p Principal) Reply {
		return s.Handle(ctx, p, ParseMessage([]byte(modernBody("tools/call", `"name":"block"`))), false)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); block(Principal{Label: "a"}) }()
	wait(t, started, "call did not start")
	for range 3 {
		reply := block(Principal{Label: "a"})
		require.Contains(t, string(reply.Data), "calls of one key at once")
	}
	reply := s.Handle(ctx, Principal{Label: "b"}, ParseMessage([]byte(modernBody("tools/call", `"name":"echo"`))), false)
	require.Contains(t, string(reply.Data), "structuredContent")
	cancel()
	wg.Wait()
	require.Nil(t, take(cfg.Quota.(*KeyQuota), "a"), "the ended call left its place")
}
