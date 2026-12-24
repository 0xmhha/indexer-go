package graphql

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	gql "github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// chunkStore holds the heights 0..top except the missing ones, records every
// read and fails them as told. A block of txTypes holds one transaction of
// that type.
type chunkStore struct {
	*mockStorage
	top       uint64
	missing   map[uint64]bool
	broken    map[uint64]error // GetBlock of the height, and any range holding it
	rangeErr  error            // every GetBlocks
	calls     []string
	afterCall func()
	afterOne  func() // after every GetBlock
	txTypes   map[uint64]uint8
}

func (s *chunkStore) block(h uint64) *model.Block {
	b := &model.Block{Number: h}
	if typ, ok := s.txTypes[h]; ok {
		b.Transactions = []*model.Transaction{{
			Hash: common.BigToHash(new(big.Int).SetUint64(h + 1)), Type: typ, Value: new(big.Int),
			Signature: model.Signature{V: big.NewInt(0), R: big.NewInt(1), S: big.NewInt(1)},
		}}
	}
	return b
}

func (s *chunkStore) GetLatestHeight(context.Context) (uint64, error) { return s.top, nil }

func (s *chunkStore) GetBlock(_ context.Context, h uint64) (*model.Block, error) {
	s.calls = append(s.calls, fmt.Sprintf("one %d", h))
	if s.afterOne != nil {
		defer s.afterOne()
	}
	if err := s.broken[h]; err != nil {
		return nil, err
	}
	if h > s.top || s.missing[h] {
		return nil, port.ErrNotFound
	}
	return s.block(h), nil
}

func (s *chunkStore) GetBlocks(_ context.Context, from, to uint64) ([]*model.Block, error) {
	s.calls = append(s.calls, fmt.Sprintf("range %d-%d", from, to))
	if s.afterCall != nil {
		defer s.afterCall()
	}
	if s.rangeErr != nil {
		return nil, s.rangeErr
	}
	var out []*model.Block
	for h, last := from, false; !last && h <= to; h++ {
		last = h == to
		if err := s.broken[h]; err != nil {
			return nil, fmt.Errorf("failed to get block %d: %w", h, err)
		}
		if h <= s.top && !s.missing[h] {
			out = append(out, s.block(h))
		}
	}
	return out, nil
}

// visits reads [from, to] and describes each visit.
func visits(t *testing.T, ctx context.Context, s *chunkStore, r blockScan, stopAfter int) ([]string, error) {
	t.Helper()
	var seen []string
	err := scanBlocks(ctx, s, r, func(h uint64, b *model.Block, err error) (bool, error) {
		switch {
		case errors.Is(err, port.ErrNotFound):
			seen = append(seen, fmt.Sprintf("%d missing", h))
		case err != nil:
			seen = append(seen, fmt.Sprintf("%d failed", h))
		default:
			require.Equal(t, h, b.Number)
			seen = append(seen, fmt.Sprintf("%d", h))
		}
		return stopAfter == 0 || len(seen) < stopAfter, nil
	})
	return seen, err
}

func heights(from, to int) []string {
	var out []string
	step := 1
	if to < from {
		step = -1
	}
	for h := from; ; h += step {
		out = append(out, fmt.Sprint(h))
		if h == to {
			return out
		}
	}
}

func TestScanBlocks(t *testing.T) {
	ctx := t.Context()

	t.Run("ascending in chunks", func(t *testing.T) {
		s := &chunkStore{top: 200}
		seen, err := visits(t, ctx, s, blockScan{from: 10, to: 150, first: blockReadChunk}, 0)
		require.NoError(t, err)
		assert.Equal(t, heights(10, 150), seen)
		assert.Equal(t, []string{"range 10-73", "range 74-137", "range 138-150"}, s.calls)
	})

	t.Run("descending with a growing chunk, down to height 0", func(t *testing.T) {
		s := &chunkStore{top: 200}
		seen, err := visits(t, ctx, s, blockScan{from: 0, to: 140, first: 1, descending: true}, 0)
		require.NoError(t, err)
		assert.Equal(t, heights(140, 0), seen)
		assert.Equal(t, []string{"range 140-140", "range 138-139", "range 134-137", "range 126-133",
			"range 110-125", "range 78-109", "range 14-77", "range 0-13"}, s.calls)
	})

	t.Run("stops without reading a further chunk", func(t *testing.T) {
		s := &chunkStore{top: 200}
		seen, err := visits(t, ctx, s, blockScan{from: 0, to: 200, first: 1, descending: true}, 3)
		require.NoError(t, err)
		assert.Equal(t, []string{"200", "199", "198"}, seen)
		assert.Equal(t, []string{"range 200-200", "range 198-199"}, s.calls)
	})

	t.Run("missing heights", func(t *testing.T) {
		s := &chunkStore{top: 3, missing: map[uint64]bool{0: true, 2: true}}
		seen, err := visits(t, ctx, s, blockScan{from: 0, to: 4, first: blockReadChunk}, 0)
		require.NoError(t, err)
		assert.Equal(t, []string{"0 missing", "1", "2 missing", "3", "4 missing"}, seen)
		assert.Equal(t, []string{"range 0-4"}, s.calls)
	})

	t.Run("an empty range reads nothing", func(t *testing.T) {
		s := &chunkStore{top: 3}
		seen, err := visits(t, ctx, s, blockScan{from: 2, to: 1, first: blockReadChunk}, 0)
		require.NoError(t, err)
		assert.Empty(t, seen)
		assert.Empty(t, s.calls)
	})

	t.Run("ends at the largest height", func(t *testing.T) {
		for _, descending := range []bool{false, true} {
			s := &chunkStore{}
			seen, err := visits(t, ctx, s, blockScan{from: math.MaxUint64 - 1, to: math.MaxUint64, first: blockReadChunk, descending: descending}, 0)
			require.NoError(t, err)
			assert.Len(t, seen, 2)
			assert.Len(t, s.calls, 1)
		}
	})

	t.Run("a failed chunk is read one by one, only that chunk", func(t *testing.T) {
		for name, failure := range map[string]error{
			"undecodable": &model.DecodeError{Err: errors.New("bad")},
			"store":       &port.StoreError{Cause: errors.New("down")},
		} {
			s := &chunkStore{top: 200, broken: map[uint64]error{2: failure}}
			seen, err := visits(t, ctx, s, blockScan{from: 1, to: 66, first: blockReadChunk}, 0)
			require.NoError(t, err, name)
			want := heights(1, 66)
			want[1] = "2 failed"
			assert.Equal(t, want, seen, name)
			require.Len(t, s.calls, 1+64+1, name)
			assert.Equal(t, []string{"range 1-64", "one 1", "one 2", "one 3"}, s.calls[:4], name)
			assert.Equal(t, "range 65-66", s.calls[65], name)
		}
	})

	t.Run("every height of a failing store is asked for once", func(t *testing.T) {
		s := &chunkStore{top: 200, rangeErr: errors.New("down")}
		seen, err := visits(t, ctx, s, blockScan{from: 1, to: 3, first: blockReadChunk}, 0)
		require.NoError(t, err)
		assert.Equal(t, heights(1, 3), seen)
		assert.Equal(t, []string{"range 1-3", "one 1", "one 2", "one 3"}, s.calls)
	})

	t.Run("the reread stops with the caller", func(t *testing.T) {
		s := &chunkStore{top: 200, broken: map[uint64]error{1: &port.StoreError{Cause: errors.New("down")}}}
		seen, err := visits(t, ctx, s, blockScan{from: 1, to: 60, first: blockReadChunk, descending: true}, 2)
		require.NoError(t, err)
		assert.Equal(t, []string{"60", "59"}, seen)
		assert.Equal(t, []string{"range 1-60", "one 60", "one 59"}, s.calls)
	})

	t.Run("the reread stops with the context", func(t *testing.T) {
		during, cancel := context.WithCancel(ctx)
		defer cancel()
		s := &chunkStore{top: 200, rangeErr: errors.New("down"), afterOne: cancel}
		seen, err := visits(t, during, s, blockScan{from: 0, to: 200, first: blockReadChunk}, 0)
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, []string{"0"}, seen)
		assert.Equal(t, []string{"range 0-63", "one 0"}, s.calls)
	})

	t.Run("the caller's error ends the scan", func(t *testing.T) {
		s := &chunkStore{top: 200}
		stop := errors.New("stop")
		err := scanBlocks(ctx, s, blockScan{from: 0, to: 200, first: blockReadChunk},
			func(uint64, *model.Block, error) (bool, error) { return true, stop })
		require.ErrorIs(t, err, stop)
		assert.Len(t, s.calls, 1)
	})

	t.Run("an ended context", func(t *testing.T) {
		ended, cancel := context.WithCancel(ctx)
		cancel()
		s := &chunkStore{top: 200}
		seen, err := visits(t, ended, s, blockScan{from: 0, to: 200, first: blockReadChunk}, 0)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, seen)
		assert.Empty(t, s.calls)

		during, cancel := context.WithCancel(ctx)
		s = &chunkStore{top: 200, rangeErr: errors.New("interrupted"), afterCall: cancel}
		seen, err = visits(t, during, s, blockScan{from: 0, to: 200, first: blockReadChunk}, 0)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, seen)
		assert.Len(t, s.calls, 1)
	})
}

// TestBlockRangeQueriesWithAnUnreadableBlock pins the answers of the three
// block range reads when one block cannot be decoded or the store fails.
// An expected number of heights limits a read, and an expectation that stays
// too low does not leave the scan reading a few heights at a time.
func TestScanBlocksReadsWhatTheCallerExpects(t *testing.T) {
	for _, tc := range []struct {
		expected uint64
		want     []uint64
	}{
		{100, []uint64{1, 2, 4, 8, 16, 32, 64, 64, 64}},
		{5, []uint64{1, 2, 4, 5, 5, 5, 5, 6, 8, 10, 12, 15}},
		{0, []uint64{1, 1, 1, 1, 1, 1, 1, 1, 2, 2, 3, 3, 4}},
	} {
		scan := blockScan{first: 1, expected: func(uint64) uint64 { return tc.expected }}
		var got []uint64
		visited, size := uint64(0), scan.chunkSize(1, 0)
		for range tc.want {
			got = append(got, size)
			visited += size
			size = scan.chunkSize(2*size, visited)
		}
		require.Equal(t, tc.want, got, "expected %d", tc.expected)
	}
}

func TestBlockRangeQueriesWithAnUnreadableBlock(t *testing.T) {
	execute := func(t *testing.T, s *chunkStore, query string) (map[string]interface{}, []string) {
		t.Helper()
		handler, err := NewHandler(s, zap.NewNop())
		require.NoError(t, err)
		res := handler.ExecuteQuery(query, nil)
		var messages []string
		for _, e := range res.Errors {
			messages = append(messages, e.Message)
		}
		data, _ := res.Data.(map[string]interface{})
		return data, messages
	}
	bad := map[uint64]error{2: &model.DecodeError{Err: errors.New("bad")}}

	data, errs := execute(t, &chunkStore{top: 3, broken: bad},
		`{ blocksRange(startNumber: "1", endNumber: "3") { count blocks { number } } }`)
	require.Empty(t, errs)
	br := data["blocksRange"].(map[string]interface{})
	assert.Equal(t, 2, br["count"])
	assert.Equal(t, []interface{}{map[string]interface{}{"number": "1"}, map[string]interface{}{"number": "3"}}, br["blocks"])

	for _, query := range []string{
		`{ transactions(filter: {blockNumberFrom: "1", blockNumberTo: "3"}) { totalCount } }`,
		`{ transactions(filter: {type: 2}) { totalCount } }`,
	} {
		_, errs = execute(t, &chunkStore{top: 3, broken: bad}, query)
		assert.Equal(t, []string{"internal error"}, errs, query)
	}

}

// TestBlockRangeQueriesWithAFailingHeight: a store failure at one height
// answers as reading the blocks one by one did.
func TestBlockRangeQueriesWithAFailingHeight(t *testing.T) {
	execute := func(t *testing.T, s *chunkStore, query string) *gql.Result {
		t.Helper()
		handler, err := NewHandler(s, zap.NewNop())
		require.NoError(t, err)
		return handler.ExecuteQuery(query, nil)
	}
	storeDown := func(h uint64) map[uint64]error {
		return map[uint64]error{h: &port.StoreError{Cause: errors.New("down")}}
	}

	t.Run("blocksRange drops only that block", func(t *testing.T) {
		res := execute(t, &chunkStore{top: 100, broken: storeDown(50)},
			`{ blocksRange(startNumber: "1", endNumber: "100") { count } }`)
		require.Empty(t, res.Errors)
		assert.Equal(t, 99, res.Data.(map[string]interface{})["blocksRange"].(map[string]interface{})["count"])
	})

	t.Run("a full page does not fail on a height below it", func(t *testing.T) {
		s := &chunkStore{top: 10, broken: storeDown(5), txTypes: map[uint64]uint8{10: 0, 9: 0, 8: 0, 7: 0}}
		res := execute(t, s, `{ transactions(pagination: {limit: 3}, filter: {type: 0}) { nodes { blockNumber } } }`)
		require.Empty(t, res.Errors)
		assert.Len(t, res.Data.(map[string]interface{})["transactions"].(map[string]interface{})["nodes"], 3)
		assert.NotContains(t, s.calls, "one 5")
	})

	t.Run("the ranged scan names the height", func(t *testing.T) {
		// An error of no particular kind is one a client reads.
		s := &chunkStore{top: 100, broken: map[uint64]error{50: errors.New("down")}}
		res := execute(t, s, `{ transactions(filter: {blockNumberFrom: "1", blockNumberTo: "100"}) { totalCount } }`)
		require.Len(t, res.Errors, 1)
		assert.Equal(t, "failed to get block 50: down", res.Errors[0].Message)
	})
}

// TestRecentTransactionsStopsAtTheScanLimit: a scan that fills no page reads
// down to the lowest height of its limit and reports it.
func TestRecentTransactionsStopsAtTheScanLimit(t *testing.T) {
	const top = maxUnboundedScan + 5
	const lowest = top - maxUnboundedScan + 1
	// The only match is at the lowest height; one below it is out of reach.
	s := &chunkStore{top: top, txTypes: map[uint64]uint8{lowest: 2, lowest - 1: 2}}
	handler, err := NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	res := handler.ExecuteQuery(`{ transactions(filter: {type: 2}) { nodes { blockNumber } scannedThrough } }`, nil)
	require.Empty(t, res.Errors)
	data := res.Data.(map[string]interface{})["transactions"].(map[string]interface{})
	assert.Equal(t, fmt.Sprint(lowest), data["scannedThrough"])
	assert.Equal(t, []interface{}{map[string]interface{}{"blockNumber": fmt.Sprint(lowest)}}, data["nodes"])
	require.NotEmpty(t, s.calls)
	assert.True(t, strings.HasPrefix(s.calls[len(s.calls)-1], fmt.Sprintf("range %d-", lowest)), s.calls[len(s.calls)-1])
}

// TestBlocksRangeSkipsAnUndecodableStoredBlock: the Pebble store reports the
// value it cannot decode from GetBlocks, so the other blocks are answered.
func TestBlocksRangeSkipsAnUndecodableStoredBlock(t *testing.T) {
	ctx := t.Context()
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	for h := uint64(1); h <= 3; h++ {
		require.NoError(t, store.SetBlock(ctx, &model.Block{Number: h}))
	}
	require.NoError(t, store.SetLatestHeight(ctx, 3))
	require.NoError(t, store.Put(ctx, storage.BlockKey(2), []byte("undecodable")))

	handler, err := NewHandler(store, zap.NewNop())
	require.NoError(t, err)
	res := handler.ExecuteQuery(`{ blocksRange(startNumber: "1", endNumber: "3") { blocks { number } } }`, nil)
	require.Empty(t, res.Errors)
	assert.Equal(t, []interface{}{map[string]interface{}{"number": "1"}, map[string]interface{}{"number": "3"}},
		res.Data.(map[string]interface{})["blocksRange"].(map[string]interface{})["blocks"])
}
