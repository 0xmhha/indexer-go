package storage

import (
	"context"
	"io"

	"github.com/cockroachdb/pebble"
)

// kvStore is what PebbleStorage reads and writes through, over the database or
// a batch. Routing every access through kv(ctx) lets a caller bind a block
// transaction (an indexed batch) to ctx so that all writes made while indexing
// one block commit atomically, and reads in the same block see those writes.
// It is also where the driver's errors are marked (failure.go).
type kvStore interface {
	Get(key []byte) ([]byte, io.Closer, error)
	NewIter(o *pebble.IterOptions) (kvIter, error)
	Set(key, value []byte, o *pebble.WriteOptions) error
	Delete(key []byte, o *pebble.WriteOptions) error
	DeleteRange(start, end []byte, o *pebble.WriteOptions) error
}

// blockTxKey is the context key under which a block transaction is bound.
type blockTxKey struct{}

// blockTxBinding is what a block transaction stores in a context.
type blockTxBinding struct {
	owner *PebbleStorage
	batch *pebble.Batch
	tx    *BlockTx // nil when only a batch is bound (tests)
}

// kv returns the store that reads and writes for ctx should use: the batch of
// the block transaction bound to ctx by this storage instance, or the DB.
func (s *PebbleStorage) kv(ctx context.Context) kvStore {
	if b := s.boundBatch(ctx); b != nil {
		return kvBatch{b}
	}
	return kvDB{s.db}
}

func (s *PebbleStorage) boundBatch(ctx context.Context) *pebble.Batch {
	if ctx == nil {
		return nil
	}
	if tx, ok := ctx.Value(blockTxKey{}).(*blockTxBinding); ok && tx.owner == s {
		return tx.batch
	}
	return nil
}

// kvDB returns the store over the database itself, whatever ctx is bound to.
func (s *PebbleStorage) kvDB() kvDB { return kvDB{s.db} }

// newBatch returns a write batch for a single storage method. Commit it with
// commitBatch so that it joins the bound block transaction when there is one.
func (s *PebbleStorage) newBatch(ctx context.Context) *pebble.Batch {
	return s.db.NewBatch()
}

// commitBatch commits a batch created by newBatch. Inside a block transaction
// the operations are applied to the block batch instead and become durable
// when the block commits. In both cases the caller still closes b.
func (s *PebbleStorage) commitBatch(ctx context.Context, b *pebble.Batch, opts *pebble.WriteOptions) error {
	if outer := s.boundBatch(ctx); outer != nil {
		return failed(outer.Apply(b, nil))
	}
	return failed(b.Commit(opts))
}

// newBatchCtx returns a Batch wrapper whose Commit goes through commitBatch
// with ctx. The exported NewBatch keeps committing straight to the DB.
func (s *PebbleStorage) newBatchCtx(ctx context.Context) *pebbleBatch {
	return &pebbleBatch{storage: s, batch: s.newBatch(ctx), ctx: ctx}
}
