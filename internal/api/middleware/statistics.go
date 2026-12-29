package middleware

// The statistic gate bounds how many statistic queries of one chain run at
// once. A statistic query reads a block range or a whole set of the chain and
// holds a database connection meanwhile, so a few of them at once could take
// every connection that short reads and ingest need.

import (
	"context"
	"time"

	"github.com/0xmhha/indexer-go/internal/constants"
)

// StatisticsBusyError refuses a statistic query that waited its whole wait
// without getting a slot.
type StatisticsBusyError struct {
	RetryAfter time.Duration // when to repeat the request
}

func (*StatisticsBusyError) Error() string {
	return "too many statistic queries are running; retry later"
}

// Extensions is what GraphQL adds to the error and JSON-RPC gives as its data.
func (e *StatisticsBusyError) Extensions() map[string]interface{} {
	return map[string]interface{}{"code": constants.GraphQLCodeRetryLater, "retryAfterMs": e.RetryAfter.Milliseconds()}
}

// StatisticGate holds the slots of one chain's statistic queries. A nil gate
// has no limit. It is safe for concurrent use.
//
// A caller must take its slot before it opens a query snapshot or takes a
// connection, and must not take a second one while it holds one: a caller that
// waits then holds nothing another caller needs.
type StatisticGate struct {
	slots chan struct{}
	wait  time.Duration
}

// NewStatisticGate returns a gate of n slots that a caller waits at most wait
// for, nil when n is not positive.
func NewStatisticGate(n int, wait time.Duration) *StatisticGate {
	if n <= 0 {
		return nil
	}
	return &StatisticGate{slots: make(chan struct{}, n), wait: wait}
}

// Acquire takes one slot and returns the function that gives it back, which
// the caller calls exactly once. A free slot is always taken. With none it
// waits, on the caller's goroutine, until a slot is given back, ctx ends
// (ctx.Err) or the gate's wait is over (*StatisticsBusyError).
func (g *StatisticGate) Acquire(ctx context.Context) (func(), error) {
	if g == nil {
		return func() {}, nil
	}
	if g.take() {
		return g.release, nil
	}
	timer := time.NewTimer(g.wait)
	defer timer.Stop()
	select {
	case g.slots <- struct{}{}:
		return g.release, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		if g.take() { // given back as the wait ended
			return g.release, nil
		}
		return nil, &StatisticsBusyError{RetryAfter: constants.StatisticRetryAfter}
	}
}

// take takes a free slot, if there is one.
func (g *StatisticGate) take() bool {
	select {
	case g.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (g *StatisticGate) release() { <-g.slots }
