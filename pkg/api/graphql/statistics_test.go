package graphql

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	// statWait is how long a refused query of these tests waits.
	statWait = 20 * time.Millisecond

	minersQuery  = `{ topMiners { address } }`
	heightQuery  = `{ latestHeight }`
	severalStats = `query A { latestHeight } query B { a: topMiners { address } ...S ... on Query { c: topMiners { address } } }
		fragment S on Query { b: topMiners(limit: 1) { address } }`
)

// statStore counts query snapshots and runs a hook inside the miners read.
type statStore struct {
	*mockStorage
	snapshots int
	reads     int
	miners    func(ctx context.Context) error
}

func (s *statStore) ReadSnapshot(ctx context.Context, read func(context.Context) error) error {
	s.snapshots++
	return read(ctx)
}

func (s *statStore) GetTopMiners(ctx context.Context, _ int, _, _ uint64) ([]port.MinerStats, error) {
	s.reads++
	if s.miners != nil {
		return nil, s.miners(ctx)
	}
	return nil, nil
}

func statHandler(t *testing.T, slots int, limit time.Duration) (*Handler, *statStore, *apimiddleware.StatisticGate) {
	t.Helper()
	store := &statStore{mockStorage: &mockStorage{}}
	gate := apimiddleware.NewStatisticGate(slots, statWait)
	h, err := NewHandlerWithOptions(store, zap.NewNop(), &HandlerOptions{
		Statistics: gate, Limits: Limits{MaxExecutionTime: limit}})
	require.NoError(t, err)
	return h, store, gate
}

// isFree reports whether a slot of gate can be taken.
func isFree(gate *apimiddleware.StatisticGate) bool {
	release, err := gate.Acquire(context.Background())
	if err != nil {
		return false
	}
	release()
	return true
}

func hold(t *testing.T, gate *apimiddleware.StatisticGate) func() {
	t.Helper()
	release, err := gate.Acquire(context.Background())
	require.NoError(t, err)
	return release
}

// runOperation executes the operation name of query.
func runOperation(t *testing.T, h *Handler, ctx context.Context, query, name string) *graphql.Result {
	t.Helper()
	doc, err := parser.Parse(parser.ParseParams{Source: query})
	require.NoError(t, err)
	return h.executeParsed(ctx, h.schema.schema, doc, name, nil)
}

func assertBusy(t *testing.T, result *graphql.Result) {
	t.Helper()
	assert.Nil(t, result.Data)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, map[string]interface{}{"code": "RETRY_LATER", "retryAfterMs": int64(2000)}, result.Errors[0].Extensions)
}

func TestAStatisticQueryWaitsForASlot(t *testing.T) {
	h, store, gate := statHandler(t, 1, 0)
	release := hold(t, gate)

	assertBusy(t, h.Execute(context.Background(), minersQuery, nil))
	assert.Zero(t, store.snapshots, "a waiting query holds no snapshot")
	assert.Zero(t, store.reads)

	// Other queries and introspection do not pass the gate.
	assert.Empty(t, h.Execute(context.Background(), heightQuery, nil).Errors)
	assert.Empty(t, h.Execute(context.Background(), `{ __schema { queryType { name } } }`, nil).Errors)

	release()
	assert.Empty(t, h.Execute(context.Background(), minersQuery, nil).Errors)
}

func TestOneRequestTakesOneSlot(t *testing.T) {
	h, store, gate := statHandler(t, 1, 0)
	store.miners = func(context.Context) error {
		assert.False(t, isFree(gate), "the slot is held while the query executes")
		return nil
	}
	result := runOperation(t, h, context.Background(), severalStats, "B")
	require.Empty(t, result.Errors)
	assert.Equal(t, 3, store.reads)
	assert.True(t, isFree(gate))

	// Only the selected operation counts.
	release := hold(t, gate)
	defer release()
	assert.Empty(t, runOperation(t, h, context.Background(), severalStats, "A").Errors)
	// A statistic field selected through fragments counts, directives aside.
	assertBusy(t, runOperation(t, h, context.Background(), severalStats, "B"))
	assertBusy(t, runOperation(t, h, context.Background(), `{ ...F } fragment F on Query { topMiners @skip(if: true) { address } }`, ""))
}

func TestTheSlotIsGivenBack(t *testing.T) {
	for name, tc := range map[string]struct {
		limit time.Duration
		read  func(context.Context) error
	}{
		"success": {read: func(context.Context) error { return nil }},
		"error":   {read: func(context.Context) error { return errors.New("broken") }},
		"panic":   {read: func(context.Context) error { panic(errors.New("boom")) }},
		"time limit": {limit: 50 * time.Millisecond, read: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h, store, gate := statHandler(t, 1, tc.limit)
			held := make(chan bool, 1)
			store.miners = func(ctx context.Context) error {
				held <- !isFree(gate)
				return tc.read(ctx)
			}
			h.Execute(context.Background(), minersQuery, nil)
			assert.True(t, <-held, "the slot is held while the query executes")
			assert.True(t, isFree(gate))
		})
	}
}

func TestTheSlotIsGivenBackWhenTheClientLeaves(t *testing.T) {
	h, store, gate := statHandler(t, 1, 0)
	ctx, cancel := context.WithCancel(context.Background())
	held := make(chan bool, 1)
	finish := make(chan struct{})
	defer close(finish)
	store.miners = func(context.Context) error {
		held <- !isFree(gate)
		cancel()
		<-finish
		return nil
	}
	h.Execute(ctx, minersQuery, nil)
	assert.True(t, <-held, "the slot is held while the query executes")
	assert.True(t, isFree(gate))
}

func TestTheTimeLimitDuringTheWaitAnswersAsTheTimeLimit(t *testing.T) {
	h, store, gate := statHandler(t, 1, time.Millisecond)
	defer hold(t, gate)()
	result := h.Execute(context.Background(), minersQuery, nil)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, "QUERY_TIMEOUT", result.Errors[0].Extensions["code"])
	assert.Nil(t, result.Data)
	assert.Zero(t, store.snapshots)
}

func TestAClientThatLeavesWhileWaitingIsNotAnsweredBusy(t *testing.T) {
	h, store, gate := statHandler(t, 1, 0)
	release := hold(t, gate)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := h.Execute(ctx, minersQuery, nil)
	require.Len(t, result.Errors, 1)
	assert.Equal(t, context.Canceled.Error(), result.Errors[0].Message)
	assert.Nil(t, result.Errors[0].Extensions["code"])
	assert.Zero(t, store.snapshots, "nothing executes without a slot")
	release()
	assert.True(t, isFree(gate))
}

func TestNoStatisticLimit(t *testing.T) {
	h, _, gate := statHandler(t, 0, 0)
	assert.Nil(t, gate)
	assert.Empty(t, h.Execute(context.Background(), minersQuery, nil).Errors)
}
