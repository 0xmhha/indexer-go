package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// referenceGetTransactions is GetTransactions as it was before the batch
// query: one lookup per hash. It stays as the regression baseline the batch
// implementation must match item by item.
func referenceGetTransactions(ctx context.Context, s *Store, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	txs := make([]*model.Transaction, len(hashes))
	locs := make([]*port.TxLocation, len(hashes))
	var first error
	for i, h := range hashes {
		tx, loc, err := s.GetTransaction(ctx, h)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		txs[i], locs[i] = tx, loc
	}
	return txs, locs, first
}

// referenceGetReceipts is the per-hash GetReceipts, kept like
// referenceGetTransactions.
func referenceGetReceipts(ctx context.Context, s *Store, hashes []common.Hash) ([]*model.Receipt, error) {
	out := make([]*model.Receipt, len(hashes))
	var first error
	for i, h := range hashes {
		r, err := s.GetReceipt(ctx, h)
		if err != nil {
			first = receiptBatchError(first, err)
			continue
		}
		out[i] = r
	}
	return out, first
}

// corrupt overwrites the stored encoding of a transaction and its receipt
// with bytes that do not decode.
func corrupt(t *testing.T, s *Store, h common.Hash) {
	t.Helper()
	ctx := context.Background()
	_, err := s.pool.Exec(ctx, "UPDATE transactions SET data = $2 WHERE hash = $1", h.Bytes(), []byte{0xff, 0xff, 0xff})
	require.NoError(t, err)
	_, err = s.pool.Exec(ctx, "UPDATE receipts SET data = $2 WHERE tx_hash = $1", h.Bytes(), []byte{0xff, 0xff, 0xff})
	require.NoError(t, err)
}

// requireSameError checks two errors are the same outcome: both nil, or the
// same text and the same ErrNotFound classification.
func requireSameError(t *testing.T, want, got error) {
	t.Helper()
	if want == nil {
		require.NoError(t, got)
		return
	}
	require.Error(t, got)
	require.Equal(t, want.Error(), got.Error())
	require.Equal(t, errors.Is(want, port.ErrNotFound), errors.Is(got, port.ErrNotFound))
}

// batchCases are the inputs both implementations must treat alike.
func batchCases(stored []common.Hash, corrupted common.Hash) map[string][]common.Hash {
	missing := common.Hash{0xde, 0xad}
	return map[string][]common.Hash{
		"empty":            {},
		"all stored":       stored,
		"duplicate":        {stored[0], stored[1], stored[0]},
		"missing first":    {missing, stored[0]},
		"missing last":     {stored[0], missing},
		"only missing":     {missing, {0xde, 0xae}},
		"corrupted":        {stored[0], corrupted, stored[1]},
		"missing then bad": {missing, corrupted},
		"bad then missing": {corrupted, missing},
		"reversed":         {stored[2], stored[1], stored[0]},
	}
}

// TestBatchReadsMatchLoop: the batch reads return, item by item, what the
// per-hash loop returned, including for duplicates, missing and
// undecodable items, and the empty input.
func TestBatchReadsMatchLoop(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	stored := seedTransactions(t, s, 1, 5)
	bad := seedTransactions(t, s, 2, 1)[0]
	corrupt(t, s, bad)

	for name, hashes := range batchCases(stored, bad) {
		t.Run(name, func(t *testing.T) {
			wantTxs, wantLocs, wantErr := referenceGetTransactions(ctx, s, hashes)
			gotTxs, gotLocs, gotErr := s.GetTransactions(ctx, hashes)
			require.NotNil(t, gotTxs)
			require.Equal(t, wantTxs, gotTxs)
			require.Equal(t, wantLocs, gotLocs)
			requireSameError(t, wantErr, gotErr)

			wantRs, wantRErr := referenceGetReceipts(ctx, s, hashes)
			gotRs, gotRErr := s.GetReceipts(ctx, hashes)
			require.NotNil(t, gotRs)
			require.Equal(t, wantRs, gotRs)
			requireSameError(t, wantRErr, gotRErr)
		})
	}
}

// TestBatchReadsDuplicatesAreDistinctObjects: a hash read twice yields two
// separate objects, as two lookups did.
func TestBatchReadsDuplicatesAreDistinctObjects(t *testing.T) {
	s := newTestStore(t)
	h := seedTransactions(t, s, 1, 1)[0]
	txs, _, err := s.GetTransactions(context.Background(), []common.Hash{h, h})
	require.NoError(t, err)
	require.NotSame(t, txs[0], txs[1])
	rs, err := s.GetReceipts(context.Background(), []common.Hash{h, h})
	require.NoError(t, err)
	require.NotSame(t, rs[0], rs[1])
}

// TestBatchReadsFirstErrorByIndex: with missing and undecodable items mixed,
// the error returned is the one of the lowest input index, whatever order
// the database returns rows in.
func TestBatchReadsFirstErrorByIndex(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	stored := seedTransactions(t, s, 1, 2)
	bad := seedTransactions(t, s, 2, 1)[0]
	corrupt(t, s, bad)
	missing := common.Hash{0xde, 0xad}

	_, _, err := s.GetTransactions(ctx, []common.Hash{stored[0], missing, bad})
	require.ErrorIs(t, err, port.ErrNotFound)
	_, _, err = s.GetTransactions(ctx, []common.Hash{stored[0], bad, missing})
	require.Error(t, err)
	require.NotErrorIs(t, err, port.ErrNotFound)

	// Receipts differ: a read failure wins over a missing item wherever it
	// sits (port.Reader).
	_, err = s.GetReceipts(ctx, []common.Hash{stored[0], missing, bad})
	require.Error(t, err)
	require.NotErrorIs(t, err, port.ErrNotFound)
	_, err = s.GetReceipts(ctx, []common.Hash{stored[0], bad, missing})
	require.Error(t, err)
	require.NotErrorIs(t, err, port.ErrNotFound)
}

// TestBatchReadsSplitLargeInputs: more hashes than maxHashesPerQuery are
// read in several queries and still line up with the input.
func TestBatchReadsSplitLargeInputs(t *testing.T) {
	seed := newTestStore(t)
	stored := seedTransactions(t, seed, 1, 3)
	s, tracer := openCountingStore(t, seed)
	ctx := context.Background()

	hashes := make([]common.Hash, maxHashesPerQuery+1)
	for i := range hashes {
		hashes[i] = common.Hash{0xaa, byte(i >> 8), byte(i)}
	}
	hashes[5], hashes[maxHashesPerQuery-1], hashes[maxHashesPerQuery] = stored[0], stored[1], stored[2]

	before := tracer.snapshot()
	txs, locs, err := s.GetTransactions(ctx, hashes)
	require.ErrorIs(t, err, port.ErrNotFound)
	require.Equal(t, int64(2), tracer.since(before).RoundTrips)
	require.Len(t, txs, len(hashes))
	require.Equal(t, stored[0], txs[5].Hash)
	require.Equal(t, stored[1], txs[maxHashesPerQuery-1].Hash)
	require.Equal(t, stored[2], txs[maxHashesPerQuery].Hash)
	require.Equal(t, uint64(1), locs[5].BlockHeight)
	require.Nil(t, txs[0])

	before = tracer.snapshot()
	rs, err := s.GetReceipts(ctx, hashes)
	require.ErrorIs(t, err, port.ErrNotFound)
	require.Equal(t, int64(2), tracer.since(before).RoundTrips)
	require.Equal(t, stored[2], rs[maxHashesPerQuery].TxHash)
}

// TestBatchReadsEmptyInputDoesNotQuery: no hashes, no query, and an empty
// non-nil result.
func TestBatchReadsEmptyInputDoesNotQuery(t *testing.T) {
	seed := newTestStore(t)
	s, tracer := openCountingStore(t, seed)
	before := tracer.snapshot()
	txs, locs, err := s.GetTransactions(context.Background(), nil)
	require.NoError(t, err)
	rs, err := s.GetReceipts(context.Background(), nil)
	require.NoError(t, err)
	require.NotNil(t, txs)
	require.NotNil(t, locs)
	require.NotNil(t, rs)
	require.Empty(t, txs)
	require.Equal(t, int64(0), tracer.since(before).RoundTrips)
}
