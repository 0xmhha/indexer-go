package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/puddle/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/core/port/porttest"
)

func driverFailed(err error) bool {
	var (
		connect *pgconn.ConnectError
		server  *pgconn.PgError
	)
	return errors.As(err, &connect) || errors.As(err, &server) || errors.Is(err, puddle.ErrClosedPool) ||
		// Errors flattened to text would hide their type.
		strings.Contains(err.Error(), "SQLSTATE") || strings.Contains(err.Error(), "failed to connect")
}

func storeOver(t *testing.T, dsn string) *Store {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return newStore(pool, "", Options{})
}

func TestConnectionFailuresAreMarked(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	refused := "postgres://" + address + "/x?sslmode=disable&pool_max_conns=4"

	t.Run("refused", func(t *testing.T) {
		n := porttest.RequireMarked(t, context.Background(), storeOver(t, refused), driverFailed)
		assert.Greater(t, n, 80, "methods that reached the driver")
	})
	t.Run("closed pool", func(t *testing.T) {
		s := storeOver(t, refused)
		s.pool.Close()
		n := porttest.RequireMarked(t, context.Background(), s, driverFailed)
		assert.Greater(t, n, 80)
	})
}

// TestStatementFailuresAreMarked runs every method against a schema without
// tables, so that each statement is refused by the server.
func TestStatementFailuresAreMarked(t *testing.T) {
	dsn := os.Getenv("INDEXER_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set INDEXER_TEST_POSTGRES")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close(ctx) })
	schema := fmt.Sprintf("failure_%d", time.Now().UnixNano())
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") })
	// Each case has its own store: some methods change what a store does next.
	open := func(t *testing.T) *Store {
		t.Helper()
		cfg, err := pgxpool.ParseConfig(dsn)
		require.NoError(t, err)
		cfg.MaxConns = 4
		cfg.ConnConfig.RuntimeParams["search_path"] = schema
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		require.NoError(t, err)
		t.Cleanup(pool.Close)
		return newStore(pool, schema, Options{})
	}

	t.Run("pool", func(t *testing.T) {
		s := open(t)
		// An open block or lease would keep the pool from closing, and Migrate
		// would create the tables.
		n := porttest.RequireMarked(t, ctx, s, driverFailed, "BeginBlock", "ReserveQueryReader", "Migrate")
		assert.Greater(t, n, 80)
	})
	t.Run("reserved reader", func(t *testing.T) {
		s := open(t)
		lease, err := s.ReserveQueryReader(ctx)
		require.NoError(t, err)
		require.NotNil(t, lease)
		defer lease.Close()
		n := porttest.RequireMarked(t, lease.Context(ctx), s, driverFailed, "BeginBlock", "ReserveQueryReader", "Migrate")
		assert.Greater(t, n, 80)
	})
	t.Run("block transaction", func(t *testing.T) {
		s := open(t)
		// Each statement fails on its own: one refused statement aborts the
		// transaction and the following ones are refused for that.
		bound, tx, err := s.BeginBlock(ctx)
		require.NoError(t, err)
		defer tx.Rollback()
		porttest.RequireMarked(t, bound, s, driverFailed, "BeginBlock", "RollbackTo", "ReserveQueryReader", "Migrate")
		if err := tx.Commit(); err != nil {
			var marked *port.StoreError
			assert.ErrorAs(t, err, &marked)
		}
	})
}
