// Package postgres is the PostgreSQL adapter of the storage ports in
// pkg/core/port (refactoring plan R4-2). Every process that opens the same
// database sees the same data, so one ingest process and many API
// processes can share it (R4-1).
//
// Each port's data lives in tables with the columns its queries filter and
// sort on; rows also keep the chain-neutral model encoded with
// pkg/core/model, so they read back exactly as the chain profile decoded
// them. The schema is created and upgraded by the migrations under
// migrations/ when a store opens (Migrate).
//
// A block transaction (BeginBlock) is a PostgreSQL transaction bound to the
// returned context: storage calls made with that context belong to it, see
// its writes, and commit or roll back together. Like a Pebble batch, a block
// transaction is used by one goroutine at a time.
package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/big"
	"runtime/trace"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/storage/history"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// Options configure a Store.
type Options struct {
	// DSN is the connection string (postgres://user:pass@host:port/db).
	DSN string
	// Schema is the PostgreSQL schema the store's tables live in; empty
	// uses "public". It is created when missing.
	Schema string
	// MaxConns caps the connection pool; 0 keeps the pgxpool default.
	MaxConns int32
	// ReadOnly refuses writes (an API process, R4-1) and does not migrate:
	// the schema must be current.
	ReadOnly bool
	// WritablePrefixes, with ReadOnly, are key-value prefixes the store
	// still writes: the notification settings an API process manages.
	WritablePrefixes []string
	// Catalog names what QueryRows may read; nil is query.CoreCatalog.
	Catalog *query.Catalog
	// Extensions are the migrations of tables their callers own
	// (extensions.go), applied after the core ones.
	Extensions []Extension
	// OwnedPrefixes name the namespaces that belong to the caller. A
	// recorded one that Extensions does not hold is dormant: left alone.
	OwnedPrefixes []string
	// Logger takes the store's warnings, those of Open included; nil
	// drops them until SetLogger.
	Logger *zap.Logger
}

// Store implements the storage ports on PostgreSQL. It is the facade over
// Pool4Coordinator, which owns the one pool and the state every method
// shares; the ports' methods are promoted from it.
type Store struct {
	*Pool4Coordinator
	*DexAggRepo
	*KVRepo
	*CaptureRepo
	*AARepo
	*ContractRepo
	*TokenRepo
	*AddressRepo
	*BlockRepo
	*TxReceiptLogRepo
	*ReorgRepo
	*OutboxRepo
	*ExecutionRepo
	*RelationalRepo
	*DeclaredRepo
}

// Pool4Coordinator owns the single connection pool (max_conns 4) and the
// state shared by every store method: the schema, read-only mode, the
// API's reserved query connection, the execution-mode flag and the genesis
// lookup memo. The pool is reached only through its methods, except where
// TestRepositoriesDoNotTouchPool lists a direct use.
type Pool4Coordinator struct {
	pool          markedPool
	executionMode atomic.Bool
	schema        string
	readOnly      bool
	writable      []string // key-value prefixes writable although readOnly
	queryMu       sync.Mutex
	queryReader   *reservedQueryReader
	queryClosing  bool

	// orphanRetention is how many reorganization records are kept with
	// their orphaned blocks; 0 keeps all (SetOrphanRetention).
	orphanRetention atomic.Uint64

	// extensions and owned are Options.Extensions and OwnedPrefixes.
	extensions []Extension
	owned      []string
	// stale are the namespaces whose table awaits ResetDeclaredTable.
	stale sync.Map

	logger *zap.Logger

	// genesis answers for accounts without a recorded balance
	// (SetGenesisBalanceResolver).
	genesis history.GenesisBalances
}

// blockReads is the block, transaction and receipt reads that span BlockRepo
// and TxReceiptLogRepo, handed to the repositories that need both, so none of
// them reaches back to the assembled Store. The coordinator both embed is
// ambiguous here, which keeps its methods out of this view.
type blockReads struct {
	*BlockRepo
	*TxReceiptLogRepo
}

var (
	_ addressBlockSource = blockReads{}
	_ port.BlockReader   = blockReads{}
)

// newStore assembles a Store around an already opened pool. It neither
// migrates nor reads the database, so tests can attach a store to a pool
// they configured themselves.
func newStore(pool *pgxpool.Pool, schema string, opts Options) *Store {
	c := &Pool4Coordinator{pool: markedPool{pool}, schema: schema, readOnly: opts.ReadOnly, writable: opts.WritablePrefixes, logger: zap.NewNop(),
		extensions: opts.Extensions, owned: opts.OwnedPrefixes}
	c.SetLogger(opts.Logger)
	tokens := &TokenRepo{Pool4Coordinator: c}
	blocks := &BlockRepo{Pool4Coordinator: c}
	receipts := &TxReceiptLogRepo{Pool4Coordinator: c, blocks: blocks}
	reorgs := &ReorgRepo{Pool4Coordinator: c, blocks: blocks, receipts: receipts}
	s := &Store{Pool4Coordinator: c, DexAggRepo: &DexAggRepo{Pool4Coordinator: c},
		KVRepo: &KVRepo{Pool4Coordinator: c}, CaptureRepo: &CaptureRepo{Pool4Coordinator: c},
		AARepo: &AARepo{Pool4Coordinator: c}, ContractRepo: &ContractRepo{Pool4Coordinator: c},
		TokenRepo: tokens, BlockRepo: blocks, TxReceiptLogRepo: receipts,
		ReorgRepo: reorgs, OutboxRepo: &OutboxRepo{Pool4Coordinator: c}}
	// The execution methods take blocks, receipts and the orphan archive
	// through consumer interfaces.
	s.ExecutionRepo = &ExecutionRepo{Pool4Coordinator: c, blocks: blocks, receipts: receipts, orphans: reorgs}
	// The address reads take the block reads (history.Source needs
	// GetReceiptsByBlockNumber and port.BlockReader needs GetTransaction),
	// token descriptions, the execution balances and the structured list
	// queries through their consumer interfaces, so ExecutionRepo and
	// RelationalRepo are built first.
	reads := blockReads{BlockRepo: blocks, TxReceiptLogRepo: receipts}
	s.RelationalRepo = &RelationalRepo{Pool4Coordinator: c, catalog: opts.Catalog, gate: make(relationalGate, c.relationalSlots())}
	receipts.relational = briefRelational{s.RelationalRepo}
	s.DeclaredRepo = &DeclaredRepo{Pool4Coordinator: c, relational: s.RelationalRepo}
	s.AddressRepo = &AddressRepo{Pool4Coordinator: c, blocks: reads, tokens: tokens, execution: s.ExecutionRepo,
		relational: briefRelational{s.RelationalRepo}, features: s.KVRepo, columns: receipts}
	// Search reads blocks, transactions and receipts through the same
	// port.BlockReader.
	s.ContractRepo.blocks = reads
	return s
}

// Open connects to the database, creates the schema when missing, and
// brings it and its extensions to the current version unless the store is
// read-only.
func Open(ctx context.Context, opts Options) (*Store, error) {
	if err := checkExtensionOptions(opts); err != nil {
		return nil, err
	}
	cfg, schema, err := poolConfig(opts)
	if err != nil {
		return nil, err
	}
	if opts.Catalog == nil {
		if opts.Catalog, err = query.CoreCatalog(); err != nil {
			return nil, fmt.Errorf("postgres: %w", err)
		}
	}
	if !opts.ReadOnly {
		// Create the schema before the pool's connections use it.
		conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig)
		if err != nil {
			return nil, fmt.Errorf("postgres: connect: %w", err)
		}
		// CREATE SCHEMA IF NOT EXISTS is not safe against itself running
		// concurrently (a unique violation), so processes opening a new
		// schema together take the migration lock first.
		err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrateLock); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+pgx.Identifier{schema}.Sanitize())
			return err
		})
		_ = conn.Close(ctx)
		if err != nil {
			return nil, fmt.Errorf("postgres: create schema %s: %w", schema, err)
		}
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: connect: %w", err)
	}
	s := newStore(pool, schema, opts)
	core := s.Migrate
	if opts.ReadOnly {
		core = s.checkVersion
	}
	if err := core(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := s.loadExecutionMode(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	// Execution mode rewinds past undo_block, which extension tables rely on.
	if len(opts.Extensions) > 0 && s.executionMode.Load() {
		pool.Close()
		return nil, fmt.Errorf("postgres: a database in execution mode takes no extension tables")
	}
	if err := s.migrateExtensions(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the connection pool.
func (s *Pool4Coordinator) Close() error {
	s.queryMu.Lock()
	s.queryClosing = true
	if s.queryReader != nil {
		s.queryReader.close()
		s.queryReader = nil
	}
	s.queryMu.Unlock()
	s.pool.Close()
	return nil
}

// querier is a connection pool or a transaction.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// blockTxKey is the context key a block transaction is bound under.
type blockTxKey struct{}

// q returns where a call made with ctx runs: the block transaction of this
// store bound to ctx, or the pool.
func (s *Pool4Coordinator) q(ctx context.Context) querier {
	if tx := s.boundTx(ctx); tx != nil {
		return tx.q()
	}
	if ctx != nil {
		if view, ok := ctx.Value(executionReadKey{}).(*executionReadView); ok && view.owner == s {
			return view
		}
		if reader, ok := ctx.Value(queryReaderKey{}).(*reservedQueryReader); ok && reader.owner == s {
			return reader
		}
	}
	return s.pool
}

func (s *Pool4Coordinator) boundTx(ctx context.Context) *blockTx {
	if ctx == nil {
		return nil
	}
	if tx, ok := ctx.Value(blockTxKey{}).(*blockTx); ok && tx.owner == s && !tx.done {
		return tx
	}
	return nil
}

// write checks that the store accepts writes.
func (s *Pool4Coordinator) write() error {
	if s.readOnly {
		return port.ErrReadOnly
	}
	return nil
}

// writeKey checks that the store accepts a write of a key-value key: any
// key, or with ReadOnly a key under a writable prefix.
func (s *Pool4Coordinator) writeKey(key []byte) error {
	if !s.readOnly {
		return nil
	}
	for _, p := range s.writable {
		if bytes.HasPrefix(key, []byte(p)) {
			return nil
		}
	}
	return port.ErrReadOnly
}

// inTx runs fn in the block transaction bound to ctx, or in a transaction
// of its own, so a method's writes apply together.
func (s *Pool4Coordinator) inTx(ctx context.Context, fn func(q querier) error) error {
	if s.executionReadBound(ctx) {
		return port.ErrReadOnly
	}
	if err := s.write(); err != nil {
		return err
	}
	if tx := s.boundTx(ctx); tx != nil {
		return fn(tx.q())
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(tx) })
}

// blockTx is an open block transaction.
type blockTx struct {
	owner  *Pool4Coordinator
	tx     pgx.Tx
	done   bool
	height *uint64

	// pending are queued writes (pending.go); balances the latest balance
	// of each account the transaction read or updated.
	pending  *pgx.Batch
	balances map[common.Address]*big.Int
	dirty    map[common.Address]bool // balances not written since the last flush
	// recorded is whether each prefetched account has a balance record
	// (PrefetchBalances), kept as the transaction writes balances.
	recorded map[common.Address]bool
}

var _ port.BlockTransactor = (*Store)(nil)

// BeginBlock implements port.BlockTransactor.
func (s *Pool4Coordinator) BeginBlock(ctx context.Context) (context.Context, port.BlockTx, error) {
	if s.executionReadBound(ctx) {
		return nil, nil, port.ErrReadOnly
	}
	if s.executionMode.Load() {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		return nil, nil, port.ErrInvalidData
	}
	if err := s.write(); err != nil {
		return nil, nil, err
	}
	// The transaction outlives the call's context: it ends with Commit or
	// Rollback.
	tx, err := s.pool.Begin(context.WithoutCancel(ctx))
	if err != nil {
		return nil, nil, fmt.Errorf("postgres: begin block transaction: %w", err)
	}
	// The tracked tables record their changes for undo (migration 0006).
	if _, err := (transactionQuery{tx}).Exec(ctx, "SELECT set_config('indexer.undo', 'on', true)"); err != nil {
		_ = tx.Rollback(context.Background())
		return nil, nil, fmt.Errorf("postgres: begin block transaction: %w", err)
	}
	bt := &blockTx{owner: s, tx: tx}
	return context.WithValue(ctx, blockTxKey{}, bt), bt, nil
}

// SetHeight implements port.BlockTx.
func (t *blockTx) SetHeight(height uint64) {
	t.height = &height
	// The undo trigger and the undo-by-height tables record the height
	// with each write (migration 0012).
	t.queue("SELECT set_config('indexer.height', $1, true)", strconv.FormatUint(height, 10))
}

// UndoWindow is how many recent blocks can be rolled back, as in the
// Pebble store.
const UndoWindow = 128

// Commit implements port.BlockTx. With a height, the changes the
// transaction recorded become the block's undo (replacing an earlier record
// of the height) and the record that leaves the window is dropped; without
// one they are discarded.
func (t *blockTx) Commit() error {
	region := trace.StartRegion(context.Background(), "postgres.projectionCommit")
	defer region.End()
	if trace.IsEnabled() && t.height != nil {
		trace.Logf(context.Background(), "feed.block", "%d", *t.height)
	}
	if t.done {
		return port.ErrBlockTxDone
	}
	t.done = true
	ctx := context.Background()
	if err := t.flush(ctx); err != nil {
		_ = t.tx.Rollback(ctx)
		return fmt.Errorf("postgres: commit block transaction: %w", err)
	}
	if err := t.recordUndo(ctx); err != nil {
		_ = t.tx.Rollback(ctx)
		return fmt.Errorf("postgres: record undo: %w", err)
	}
	if err := t.tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit block transaction: %w", err)
	}
	return nil
}

func (t *blockTx) recordUndo(ctx context.Context) error {
	if t.height == nil {
		_, err := t.tx.Exec(ctx, "DELETE FROM undo_log WHERE height IS NULL AND txid = txid_current()")
		return err
	}
	h := i64(*t.height)
	b := &pgx.Batch{}
	// An earlier transaction's record of the height is replaced; this
	// transaction's records carry the height already (or, written before
	// SetHeight, get it now).
	b.Queue("DELETE FROM undo_log WHERE height = $1 AND txid <> txid_current()", h)
	b.Queue("UPDATE undo_log SET height = $1 WHERE height IS NULL AND txid = txid_current()", h)
	b.Queue("INSERT INTO undo_blocks (height) VALUES ($1) ON CONFLICT DO NOTHING", h)
	if h >= UndoWindow {
		b.Queue("DELETE FROM undo_log WHERE height <= $1", h-UndoWindow)
		b.Queue("DELETE FROM undo_blocks WHERE height <= $1", h-UndoWindow)
	}
	return sendBatch(ctx, t.tx, b)
}

// Rollback implements port.BlockTx.
func (t *blockTx) Rollback() {
	if t.done {
		return
	}
	t.done = true
	_ = t.tx.Rollback(context.Background())
}

// notFound maps pgx.ErrNoRows to port.ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return port.ErrNotFound
	}
	return err
}

// i64 converts a height or index to the bigint PostgreSQL stores.
func i64(v uint64) int64 { return int64(v) }
