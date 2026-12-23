package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A query that reaches its deadline, as under the GraphQL execution time
// limit, gives its connection back and leaves the pool usable.
func TestQueryDeadlineReturnsTheConnection(t *testing.T) {
	s := newTestStore(t)
	lease, err := s.ReserveQueryReader(t.Context())
	require.NoError(t, err)
	defer lease.Close()

	for name, parent := range map[string]context.Context{"pool": t.Context(), "reservation": lease.Context(t.Context())} {
		ctx, cancel := context.WithTimeout(parent, 200*time.Millisecond)
		var n int
		err := s.q(ctx).QueryRow(ctx, "SELECT 1 FROM pg_sleep(60)").Scan(&n)
		cancel()
		require.ErrorIs(t, err, context.DeadlineExceeded, name)
		require.NoError(t, s.q(parent).QueryRow(parent, "SELECT 1").Scan(&n), name)
		// The pool drops a broken connection after the query returned.
		require.Eventually(t, func() bool { return s.pool.Stat().AcquiredConns() == 1 }, 5*time.Second, time.Millisecond, name)
	}
}

// graphql-go answers a request whose context ended while a resolver still
// reads. The snapshot must then close at once, and the resolver's later reads
// fail without reaching another connection.
func TestExecutionReadSnapshotClosesUnderAnAbandonedReader(t *testing.T) {
	s, cfg := executionFixture(t)
	require.NoError(t, s.InitExecution(t.Context(), cfg))
	lease, err := s.ReserveQueryReader(t.Context())
	require.NoError(t, err)
	defer lease.Close()
	ctx, cancel := context.WithTimeout(lease.Context(t.Context()), 500*time.Millisecond)
	defer cancel()

	closed := make(chan struct{})
	reader := make(chan []error, 1)
	start := time.Now()
	require.NoError(t, s.ReadSnapshot(ctx, func(view context.Context) error {
		go func() {
			var n int
			first := s.q(view).QueryRow(view, "SELECT 1 FROM pg_sleep(60)").Scan(&n)
			<-closed
			_, late := s.GetBlock(view, 0)
			reader <- []error{first, late}
		}()
		<-view.Done()
		return nil
	}))
	require.Less(t, time.Since(start), 10*time.Second, "closing waited for the query")
	close(closed)
	for _, err := range <-reader {
		require.Error(t, err)
	}
	require.Eventually(t, func() bool { return s.pool.Stat().AcquiredConns() == 1 }, 5*time.Second, time.Millisecond, "only the reservation")
	require.NoError(t, s.ReadSnapshot(lease.Context(t.Context()), func(view context.Context) error {
		_, err := s.GetBlock(view, 0)
		return err
	}))
}
