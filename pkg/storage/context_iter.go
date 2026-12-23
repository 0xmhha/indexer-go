package storage

import (
	"context"

	"github.com/cockroachdb/pebble"
)

// ctxIter is an iterator that ends once its context does, so that a scan no
// one waits for stops. Error then returns the context's error: a scan must
// check it before it uses what it collected.
type ctxIter struct {
	kvIter
	ctx context.Context
	err error
}

// newCtxIter returns a context-bound iterator over what ctx reads. Scans whose
// length grows with the stored data use it.
func (s *PebbleStorage) newCtxIter(ctx context.Context, o *pebble.IterOptions) (*ctxIter, error) {
	it, err := s.kv(ctx).NewIter(o)
	if err != nil {
		return nil, err
	}
	return &ctxIter{kvIter: it, ctx: ctx}, nil
}

func (i *ctxIter) live() bool {
	if i.err == nil {
		i.err = i.ctx.Err()
	}
	return i.err == nil
}

// First moves to the first entry.
func (i *ctxIter) First() bool { return i.live() && i.kvIter.First() }

// Last moves to the last entry.
func (i *ctxIter) Last() bool { return i.live() && i.kvIter.Last() }

// Next moves to the next entry.
func (i *ctxIter) Next() bool { return i.live() && i.kvIter.Next() }

// Prev moves to the previous entry.
func (i *ctxIter) Prev() bool { return i.live() && i.kvIter.Prev() }

// SeekGE moves to the first entry at or after key.
func (i *ctxIter) SeekGE(key []byte) bool { return i.live() && i.kvIter.SeekGE(key) }

// SeekLT moves to the last entry before key.
func (i *ctxIter) SeekLT(key []byte) bool { return i.live() && i.kvIter.SeekLT(key) }

// Valid reports whether the iterator is on an entry.
func (i *ctxIter) Valid() bool { return i.live() && i.kvIter.Valid() }

// Error returns the context's error once it ended the scan, else the
// iterator's.
func (i *ctxIter) Error() error {
	if i.err != nil {
		return i.err
	}
	return i.kvIter.Error()
}
