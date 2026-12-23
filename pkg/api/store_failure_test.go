package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
)

// failingStore fails the block reads with err.
type failingStore struct {
	port.QueryStore
	err error
}

func (s failingStore) GetLatestHeight(context.Context) (uint64, error) { return 0, s.err }

func (s failingStore) GetBlock(context.Context, uint64) (*model.Block, error) { return nil, s.err }

const storeFailureQuery = `{ block(number: "1") { hash } }`

// assertStoreFailure serves a block over store by POST, GET and REST: each
// answers the fixed text and nothing of the cause, which the log has.
func assertStoreFailure(t *testing.T, store port.QueryStore, cause string, private ...string) {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	s, err := NewServer(asmConfig(), zap.New(core), store)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Stop(context.Background())) })

	for name, body := range map[string]string{
		"POST": asmGraphQL(s, "/graphql", storeFailureQuery),
		"GET":  asmDo(s, http.MethodGet, "/graphql?query="+url.QueryEscape(storeFailureQuery), "").Body.String(),
		"REST": asmDo(s, http.MethodGet, "/v1/blocks", "").Body.String(),
	} {
		assert.Contains(t, body, `"message":"internal error"`, name)
		for _, part := range private {
			assert.NotContains(t, body, part, name)
		}
	}
	var text strings.Builder
	for _, e := range logs.All() {
		fmt.Fprintln(&text, e.Message, e.ContextMap())
	}
	assert.Contains(t, text.String(), cause, "the cause is logged")
}

func TestStoreFailuresAnswerFixedMessage(t *testing.T) {
	driver := errors.New("placeholder-host refused placeholder-user for placeholder_table")
	open := func(t *testing.T) *storage.PebbleStorage {
		t.Helper()
		store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	t.Run("marked driver error", func(t *testing.T) {
		err := fmt.Errorf("failed to read placeholder_table: %w", &port.StoreError{Cause: driver})
		assertStoreFailure(t, failingStore{open(t), err}, "placeholder-host", "placeholder")
	})
	t.Run("foreign error", func(t *testing.T) {
		err := &url.Error{Op: "Post", URL: "http://placeholder-host/placeholder-path", Err: driver}
		assertStoreFailure(t, failingStore{open(t), err}, "placeholder-host", "placeholder")
	})
	t.Run("undecodable row", func(t *testing.T) {
		store := open(t)
		ctx := context.Background()
		require.NoError(t, store.SetLatestHeight(ctx, 1))
		require.NoError(t, store.Put(ctx, storage.BlockKey(1), []byte("garbage")))
		assertStoreFailure(t, store, "encoding version", "encoding version", "decode", "rlp", "model:")
	})
}

// severable forwards connections to the database until sever.
type severable struct {
	listener net.Listener
	mu       sync.Mutex
	conns    []net.Conn
	wg       sync.WaitGroup
}

func newSeverable(t *testing.T, target string) *severable {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	p := &severable{listener: listener}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				_ = in.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			p.wg.Add(2)
			go func() { defer p.wg.Done(); _, _ = io.Copy(in, out); _ = in.Close() }()
			go func() { defer p.wg.Done(); _, _ = io.Copy(out, in); _ = out.Close() }()
		}
	}()
	t.Cleanup(p.sever)
	return p
}

func (p *severable) sever() {
	_ = p.listener.Close()
	p.mu.Lock()
	for _, c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
	p.wg.Wait()
}

func TestPostgresFailuresAnswerFixedMessage(t *testing.T) {
	dsn := os.Getenv("INDEXER_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("set INDEXER_TEST_POSTGRES")
	}
	ctx := context.Background()
	open := func(t *testing.T, through string) (*postgres.Store, *pgx.Conn, string) {
		t.Helper()
		schema := fmt.Sprintf("api_failure_%d", time.Now().UnixNano())
		store, err := postgres.Open(ctx, postgres.Options{DSN: through, Schema: schema, MaxConns: 4})
		require.NoError(t, err)
		admin, err := pgx.Connect(ctx, dsn)
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, store.Close())
			_, err := admin.Exec(ctx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
			require.NoError(t, err)
			require.NoError(t, admin.Close(ctx))
		})
		require.NoError(t, store.SetBlock(ctx, &model.Block{Number: 1, Hash: common.Hash{1}}))
		require.NoError(t, store.SetLatestHeight(ctx, 1))
		return store, admin, pgx.Identifier{schema}.Sanitize()
	}
	t.Run("statement error", func(t *testing.T) {
		store, admin, schema := open(t, dsn)
		_, err := admin.Exec(ctx, "ALTER VIEW "+schema+".exec_visible_blocks RENAME TO placeholder_view")
		require.NoError(t, err)
		assertStoreFailure(t, store, "SQLSTATE", "SQLSTATE", "relation", "exec_visible", "placeholder")
	})
	t.Run("undecodable row", func(t *testing.T) {
		store, admin, schema := open(t, dsn)
		_, err := admin.Exec(ctx, "UPDATE "+schema+".blocks SET data = $1", []byte("garbage"))
		require.NoError(t, err)
		assertStoreFailure(t, store, "encoding version", "encoding version", "decode", "rlp", "model:")
	})
	t.Run("connection refused", func(t *testing.T) {
		parsed, err := url.Parse(dsn)
		require.NoError(t, err)
		proxy := newSeverable(t, parsed.Host)
		parsed.Host = proxy.listener.Addr().String()
		query := parsed.Query()
		query.Set("sslmode", "disable")
		parsed.RawQuery = query.Encode()
		store, _, _ := open(t, parsed.String())
		proxy.sever()
		assertStoreFailure(t, store, "127.0.0.1", "127.0.0.1", "indexer", "dial", "connect")
	})
}
