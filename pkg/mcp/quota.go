package mcp

import (
	recency "container/list"
	"fmt"
	"math"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/0xmhha/indexer-go/internal/constants"
)

// The limits a Refusal names.
const (
	LimitCallsPerMinute  = "calls_per_minute"
	LimitConcurrentCalls = "concurrent_calls"
	LimitActiveKeys      = "active_keys"
)

const (
	// defaultQuotaKeys is how many keys a KeyQuota remembers.
	defaultQuotaKeys = 1024
	// busyRetry is what a caller over a limit on running calls is told to
	// wait: when a call ends cannot be known.
	busyRetry = time.Second
)

// Quota bounds the calls of one principal that reach a backend. A server asks
// it before a call takes one of the slots all callers share, so a refused
// call waits for none. It keeps one principal from taking every slot only
// when its calls at once are fewer than the slots, which is for whoever
// builds both to see to.
type Quota interface {
	// Admit takes one call of label. It returns either what ends the call,
	// to be called once, or why the call is refused.
	Admit(label string) (release func(), refused *Refusal)
}

// Refusal says which limit refused a call.
type Refusal struct {
	// Limit is one of the Limit constants and Max its value.
	Limit string
	Max   int
	// RetryAfter is how long to wait before the next try.
	RetryAfter time.Duration
}

// seconds is RetryAfter in whole seconds, at least 1.
func (r Refusal) seconds() int {
	return max(1, int(math.Ceil(r.RetryAfter.Seconds())))
}

func (r Refusal) text() string {
	what := map[string]string{
		LimitCallsPerMinute:  "calls of one key a minute",
		LimitConcurrentCalls: "calls of one key at once",
		LimitActiveKeys:      "keys with a call at once",
	}[r.Limit]
	return fmt.Sprintf("quota exceeded: at most %d %s; retry after %d seconds", r.Max, what, r.seconds())
}

// data is the structured form of the refusal.
func (r Refusal) data() result {
	return result{"limit": r.Limit, "max": r.Max, "retryAfterSeconds": r.seconds()}
}

// QuotaLimits are the limits of a KeyQuota. A zero field takes its default.
type QuotaLimits struct {
	// CallsPerMinute is the calls a key may start in a minute. They refill
	// one by one, and a key that was idle may use all of them at once.
	CallsPerMinute int
	// ConcurrentCalls is the calls of a key that run or wait at once.
	ConcurrentCalls int
	// MaxKeys is how many keys are remembered (1024).
	MaxKeys int
}

// KeyQuota is the Quota of each principal label. It is safe for concurrent
// use.
type KeyQuota struct {
	limits QuotaLimits
	now    func() time.Time

	mu sync.Mutex
	// keys holds the elements of recent by label; recent has the key used
	// last at its front.
	keys   map[string]*recency.Element
	recent *recency.List
}

type keyState struct {
	label   string
	bucket  *rate.Limiter
	running int
}

// NewKeyQuota returns a quota of limits; now is the clock, time.Now when nil.
// A limit over its upper bound is refused.
func NewKeyQuota(limits QuotaLimits, now func() time.Time) (*KeyQuota, error) {
	limits.CallsPerMinute = orDefault(limits.CallsPerMinute, constants.DefaultMCPCallsPerMinute)
	limits.ConcurrentCalls = orDefault(limits.ConcurrentCalls, constants.DefaultMCPConcurrentCalls)
	limits.MaxKeys = orDefault(limits.MaxKeys, defaultQuotaKeys)
	if limits.CallsPerMinute > constants.MaxMCPCallsPerMinute || limits.ConcurrentCalls > constants.MaxMCPConcurrentCalls {
		return nil, fmt.Errorf("mcp: a quota is at most %d calls a minute and %d calls at once",
			constants.MaxMCPCallsPerMinute, constants.MaxMCPConcurrentCalls)
	}
	if now == nil {
		now = time.Now
	}
	return &KeyQuota{limits: limits, now: now, keys: map[string]*recency.Element{}, recent: recency.New()}, nil
}

// Admit implements Quota. A refused call takes nothing.
func (q *KeyQuota) Admit(label string) (func(), *Refusal) {
	q.mu.Lock()
	defer q.mu.Unlock()
	state := q.state(label)
	if state == nil {
		return nil, &Refusal{Limit: LimitActiveKeys, Max: q.limits.MaxKeys, RetryAfter: busyRetry}
	}
	if state.running >= q.limits.ConcurrentCalls {
		return nil, &Refusal{Limit: LimitConcurrentCalls, Max: q.limits.ConcurrentCalls, RetryAfter: busyRetry}
	}
	now := q.now()
	reservation := state.bucket.ReserveN(now, 1)
	if delay := reservation.DelayFrom(now); delay > 0 {
		reservation.CancelAt(now)
		return nil, &Refusal{Limit: LimitCallsPerMinute, Max: q.limits.CallsPerMinute, RetryAfter: delay}
	}
	state.running++
	return func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		state.running--
	}, nil
}

// state returns the state of label; q.mu is held. A new label over MaxKeys
// takes the place of the one unused longest that runs no call, and gets nil
// when every one runs a call.
func (q *KeyQuota) state(label string) *keyState {
	if e, ok := q.keys[label]; ok {
		q.recent.MoveToFront(e)
		return e.Value.(*keyState)
	}
	if len(q.keys) >= q.limits.MaxKeys {
		e := q.recent.Back()
		for e != nil && e.Value.(*keyState).running > 0 {
			e = e.Prev()
		}
		if e == nil {
			return nil
		}
		delete(q.keys, e.Value.(*keyState).label)
		q.recent.Remove(e)
	}
	n := q.limits.CallsPerMinute
	state := &keyState{label: label, bucket: rate.NewLimiter(rate.Limit(float64(n)/60), n)}
	q.keys[label] = q.recent.PushFront(state)
	return state
}
