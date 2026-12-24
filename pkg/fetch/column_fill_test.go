package fetch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	storagepkg "github.com/0xmhha/indexer-go/pkg/storage"
)

// fillerStore is a Pebble store that also answers the steps of a filling.
type fillerStore struct {
	storagepkg.Storage
	mu    sync.Mutex
	calls int
	rows  []int
	fill  func(ctx context.Context, call int) (port.ColumnFillStep, error)
}

func (s *fillerStore) FillFilterColumns(ctx context.Context, maxRows int) (port.ColumnFillStep, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.rows = append(s.rows, maxRows)
	s.mu.Unlock()
	return s.fill(ctx, call)
}

func (s *fillerStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

var quickFill = columnFillTiming{pause: time.Millisecond, retry: time.Millisecond}

func newFillFetcher(t *testing.T, fill func(context.Context, int) (port.ColumnFillStep, error)) (*Fetcher, *fillerStore, *observer.ObservedLogs) {
	t.Helper()
	pebble, err := storagepkg.NewPebbleStorage(storagepkg.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = pebble.Close() })
	store := &fillerStore{Storage: pebble, fill: fill}
	core, logs := observer.New(zap.InfoLevel)
	f := NewFetcher(newMockClient(), store, &Config{BatchSize: 1, NumWorkers: 1, RetryDelay: time.Millisecond}, zap.New(core), nil)
	t.Cleanup(f.Close)
	return f, store, logs
}

// steps answers the steps in order and the last one from then on.
func steps(list ...port.ColumnFillStep) func(context.Context, int) (port.ColumnFillStep, error) {
	return func(_ context.Context, call int) (port.ColumnFillStep, error) {
		return list[min(call, len(list))-1], nil
	}
}

func TestColumnFillRunsOnTheWriterUntilDone(t *testing.T) {
	more := port.ColumnFillStep{State: port.ColumnFillMore, Rows: 3, Height: 1, End: 2}
	done := port.ColumnFillStep{State: port.ColumnFillDone, Rows: 2, Height: 2, End: 2}
	var onWriter []bool
	answer := steps(more, port.ColumnFillStep{State: port.ColumnFillWaiting, End: 2}, done)
	f, store, logs := newFillFetcher(t, func(ctx context.Context, call int) (port.ColumnFillStep, error) {
		onWriter = append(onWriter, ctx.Value(inWriterKey{}) != nil)
		return answer(ctx, call)
	})
	f.fillColumns(t.Context(), quickFill)

	assert.Equal(t, 3, store.count())
	assert.Equal(t, []bool{true, true, true}, onWriter)
	assert.Equal(t, []int{columnFillRows, columnFillRows, columnFillRows}, store.rows)
	final := logs.FilterMessage("Filter columns filled").All()
	require.Len(t, final, 1)
	assert.Equal(t, int64(5), final[0].ContextMap()["rows"])
}

func TestColumnFillRetriesAFailedStep(t *testing.T) {
	f, store, logs := newFillFetcher(t, func(_ context.Context, call int) (port.ColumnFillStep, error) {
		switch call {
		case 1:
			return port.ColumnFillStep{}, errors.New("database unavailable")
		case 2:
			panic("boom")
		}
		return port.ColumnFillStep{State: port.ColumnFillDone, End: 1}, nil
	})
	f.fillColumns(t.Context(), quickFill)
	assert.Equal(t, 3, store.count())
	assert.Equal(t, 2, logs.FilterMessage("Filling filter columns failed; retrying").Len())
}

func TestColumnFillReportsDamagedRows(t *testing.T) {
	f, store, logs := newFillFetcher(t, steps(port.ColumnFillStep{State: port.ColumnFillIncomplete, Damaged: 2, End: 9}))
	f.fillColumns(t.Context(), quickFill)
	assert.Equal(t, 1, store.count())
	assert.Equal(t, 1, logs.FilterLevelExact(zap.WarnLevel).Len())
}

func TestColumnFillSaysNothingWithoutWork(t *testing.T) {
	f, store, logs := newFillFetcher(t, steps(port.ColumnFillStep{}))
	f.fillColumns(t.Context(), quickFill)
	assert.Equal(t, 1, store.count())
	assert.Zero(t, logs.Len())
}

func TestColumnFillSkipsDeclaredMode(t *testing.T) {
	f, store, _ := newFillFetcher(t, steps(port.ColumnFillStep{}))
	f.SetDeclared(true)
	f.StartColumnFill(t.Context())()
	assert.Zero(t, store.count())
}

func TestColumnFillSkipsAStoreWithoutColumns(t *testing.T) {
	f := newLifecycleFetcher(t, newMockClient(), &Config{BatchSize: 1, NumWorkers: 1})
	t.Cleanup(f.Close)
	f.StartColumnFill(t.Context())()
}

// TestColumnFillStopDuringStep: stop cancels the running step and returns
// only after it ended.
func TestColumnFillStopDuringStep(t *testing.T) {
	entered := make(chan struct{})
	ended := false
	f, store, _ := newFillFetcher(t, func(ctx context.Context, _ int) (port.ColumnFillStep, error) {
		close(entered)
		<-ctx.Done()
		ended = true
		return port.ColumnFillStep{}, ctx.Err()
	})
	stop := f.StartColumnFill(t.Context())
	<-entered
	stop()
	assert.True(t, ended)
	assert.Equal(t, 1, store.count())
}

// TestColumnFillEndsWithTheApplication: the context ends a waiting job, and
// writer commands run between its steps.
func TestColumnFillEndsWithTheApplication(t *testing.T) {
	f, store, _ := newFillFetcher(t, steps(port.ColumnFillStep{State: port.ColumnFillMore, End: 9}))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.fillColumns(ctx, columnFillTiming{pause: time.Hour, retry: time.Hour})
	}()
	// The writer is free while the job pauses.
	require.NoError(t, f.Exec(ctx, "other", func(context.Context) error { return nil }))
	cancel()
	<-done
	assert.LessOrEqual(t, store.count(), 1)
}
