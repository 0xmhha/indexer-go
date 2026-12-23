package storage

import (
	"context"
	"errors"
	"io"

	"github.com/cockroachdb/pebble"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// failed marks an error of Pebble as a store failure (port.StoreError). Every
// access to the database answers its errors through it. Not-found and an ended
// context are answers of their own and stay as they are.
func failed(err error) error {
	switch {
	case err == nil, errors.Is(err, pebble.ErrNotFound), err == context.Canceled, err == context.DeadlineExceeded:
		return err
	}
	return &port.StoreError{Cause: err}
}

// kvDB and kvBatch are the two kvStores. Each holds one pointer, so that
// returning one as a kvStore allocates nothing.
type (
	kvDB    struct{ db *pebble.DB }
	kvBatch struct{ b *pebble.Batch }
)

func get(r pebble.Reader, key []byte) ([]byte, io.Closer, error) {
	value, closer, err := r.Get(key)
	return value, closer, failed(err)
}

func newIter(r pebble.Reader, o *pebble.IterOptions) (kvIter, error) {
	it, err := r.NewIter(o)
	return kvIter{it}, failed(err)
}

func (d kvDB) Get(key []byte) ([]byte, io.Closer, error)        { return get(d.db, key) }
func (d kvDB) NewIter(o *pebble.IterOptions) (kvIter, error)    { return newIter(d.db, o) }
func (d kvDB) Set(k, v []byte, o *pebble.WriteOptions) error    { return failed(d.db.Set(k, v, o)) }
func (d kvDB) Delete(k []byte, o *pebble.WriteOptions) error    { return failed(d.db.Delete(k, o)) }
func (s kvBatch) Get(key []byte) ([]byte, io.Closer, error)     { return get(s.b, key) }
func (s kvBatch) NewIter(o *pebble.IterOptions) (kvIter, error) { return newIter(s.b, o) }
func (s kvBatch) Set(k, v []byte, o *pebble.WriteOptions) error { return failed(s.b.Set(k, v, o)) }
func (s kvBatch) Delete(k []byte, o *pebble.WriteOptions) error { return failed(s.b.Delete(k, o)) }
func (d kvDB) DeleteRange(a, b []byte, o *pebble.WriteOptions) error {
	return failed(d.db.DeleteRange(a, b, o))
}

func (s kvBatch) DeleteRange(a, b []byte, o *pebble.WriteOptions) error {
	return failed(s.b.DeleteRange(a, b, o))
}

// kvIter is an iterator whose errors are marked.
type kvIter struct{ *pebble.Iterator }

// Error returns the iterator's error.
func (i kvIter) Error() error { return failed(i.Iterator.Error()) }

// Close closes the iterator and returns its error.
func (i kvIter) Close() error { return failed(i.Iterator.Close()) }
