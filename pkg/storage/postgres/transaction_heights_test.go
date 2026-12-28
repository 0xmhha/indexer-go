package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

func typedTx(height uint64, index int, kind uint8, from, to common.Address) *model.Transaction {
	return &model.Transaction{Hash: common.Hash{7, byte(height), byte(height >> 8), byte(index), byte(index >> 8)},
		Type: kind, From: from, To: &to, Value: new(big.Int), BlockNumber: height, Index: uint(index),
		Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}}
}

// writeTypedBlocks stores blocks 0..head, whose transactions have the types
// kinds returns for the height.
func writeTypedBlocks(t *testing.T, s *Store, head uint64, kinds func(h uint64) []uint8) {
	t.Helper()
	ctx := t.Context()
	for h := uint64(0); h <= head; h++ {
		b := &model.Block{Number: h, Time: h + 1, Hash: common.Hash{6, byte(h), byte(h >> 8)}}
		for i, kind := range kinds(h) {
			tx := typedTx(h, i, kind, common.Address{byte(1 + (int(h)+i)%2)}, common.Address{byte(1 + i%2)})
			tx.BlockHash = b.Hash
			b.Transactions = append(b.Transactions, tx)
		}
		require.NoError(t, s.SetBlock(ctx, b))
	}
	require.NoError(t, s.SetLatestHeight(ctx, head))
}

// tracedStore is another store of seed's schema whose statements are recorded.
func tracedStore(t *testing.T, seed *Store) (*Store, *sqlRecorder) {
	t.Helper()
	ctx := context.Background()
	catalog, err := query.CoreCatalog()
	require.NoError(t, err)
	opts := Options{DSN: testDSN(t), Schema: seed.schema, MaxConns: 4, Catalog: catalog}
	cfg, schema, err := poolConfig(opts)
	require.NoError(t, err)
	recorder := &sqlRecorder{}
	cfg.ConnConfig.Tracer = recorder
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	s := newStore(pool, schema, opts)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.loadExecutionMode(ctx))
	return s, recorder
}

func TestTransactionHeights(t *testing.T) {
	s := newTestStore(t)
	// Type 2 in every block, type 3 in two, and 3 transactions of type 1 at
	// one height.
	writeTypedBlocks(t, s, 1100, func(h uint64) []uint8 {
		switch h {
		case 5:
			return []uint8{2, 3}
		case 9:
			return []uint8{2, 1, 1, 1}
		case 900:
			return []uint8{3, 3, 2}
		}
		return []uint8{2}
	})
	ctx := t.Context()
	read := func(kind int, from, to uint64) ([]uint64, uint64, bool) {
		return s.HeightsWithTransactionType(ctx, kind, from, to)
	}
	seq := func(from, to uint64) []uint64 {
		var out []uint64
		for h := from; h <= to; h++ {
			out = append(out, h)
		}
		return out
	}
	for name, c := range map[string]struct {
		kind     int
		from, to uint64
		heights  []uint64
		through  uint64
	}{
		"rare":                  {3, 0, 1100, []uint64{5, 900}, 1100},
		"several at one height": {1, 0, 1100, []uint64{9}, 1100},
		"both ends inclusive":   {3, 5, 900, []uint64{5, 900}, 900},
		"inside the ends":       {3, 6, 899, nil, 899},
		"no such type":          {4, 0, 1100, nil, 1100},
		"beyond the head":       {3, 1000, math.MaxUint64, nil, math.MaxUint64},
		"one page":              {2, 0, 199, seq(0, 199), 199},
		"five pages":            {2, 100, 1100, seq(100, 1099), 1099},
		"five pages, ending":    {2, 101, 1100, seq(101, 1100), 1100},
	} {
		t.Run(name, func(t *testing.T) {
			heights, through, ok := read(c.kind, c.from, c.to)
			require.True(t, ok)
			assert.Equal(t, c.heights, heights)
			assert.Equal(t, c.through, through)
		})
	}

	t.Run("statements", func(t *testing.T) {
		traced, recorder := tracedStore(t, s)
		count := func(kind int) (meta, queries int) {
			recorder.take()
			_, _, ok := traced.HeightsWithTransactionType(t.Context(), kind, 0, 1100)
			require.True(t, ok)
			for _, sql := range recorder.take() {
				switch statementKind(sql) {
				case "transactions":
					queries++
				case "begin", "limit", "rollback":
				default:
					meta++
				}
			}
			return meta, queries
		}
		meta, queries := count(3)
		assert.Equal(t, []int{1, 1}, []int{meta, queries}, "the first request asks whether the columns are filled")
		meta, queries = count(2)
		assert.Equal(t, []int{0, 5}, []int{meta, queries})
	})

	for name, c := range map[string]struct {
		kind     int
		from, to uint64
	}{
		"type above the column": {math.MaxInt32 + 1, 0, 10},
		"type below the column": {math.MinInt32 - 1, 0, 10},
		"start above bigint":    {3, math.MaxInt64 + 1, math.MaxUint64},
		"empty range":           {3, 10, 9},
	} {
		t.Run(name, func(t *testing.T) {
			logs := observeLogs(t, s)
			_, _, ok := read(c.kind, c.from, c.to)
			assert.False(t, ok)
			assert.Zero(t, logs.Len(), "a range that cannot be asked about is no failure")
		})
	}

	t.Run("a failed page", func(t *testing.T) {
		logs := observeLogs(t, s)
		calls := 0
		repo := s.TxReceiptLogRepo
		previous := repo.relational
		defer func() { repo.relational = previous }()
		repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			if calls++; calls == 3 {
				return nil, "", &port.StoreError{Cause: errNoQuery}
			}
			return s.QueryRows(ctx, spec)
		})
		heights, through, ok := read(2, 0, 1100)
		assert.True(t, ok)
		assert.Equal(t, seq(0, 399), heights)
		assert.Equal(t, uint64(399), through)
		assert.Equal(t, 3, calls)
		assert.Equal(t, 1, logs.Len(), "a failure is logged once")
	})

	t.Run("first page failed", func(t *testing.T) {
		logs := observeLogs(t, s)
		calls := 0
		repo := s.TxReceiptLogRepo
		previous := repo.relational
		defer func() { repo.relational = previous }()
		repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			calls++
			return nil, "", &port.StoreError{Cause: errNoQuery}
		})
		heights, through, ok := read(2, 0, 1100)
		assert.False(t, ok)
		assert.Nil(t, heights)
		assert.Zero(t, through)
		assert.Equal(t, 1, calls)
		assert.Equal(t, 1, logs.Len(), "a failure is logged once")
	})

	t.Run("a busy later page", func(t *testing.T) {
		logs := observeLogs(t, s)
		calls := 0
		repo := s.TxReceiptLogRepo
		previous := repo.relational
		defer func() { repo.relational = previous }()
		repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			if calls++; calls == 2 {
				return nil, "", fmt.Errorf("postgres: relational read: %w", errRelationalBusy)
			}
			return s.QueryRows(ctx, spec)
		})
		heights, through, ok := read(2, 0, 1100)
		assert.True(t, ok)
		assert.Equal(t, seq(0, 199), heights)
		assert.Equal(t, uint64(199), through)
		assert.Equal(t, 2, calls)
		assert.Zero(t, logs.Len(), "load is no failure")
	})

	t.Run("caller cancelled on a later page", func(t *testing.T) {
		logs := observeLogs(t, s)
		cctx, cancel := context.WithCancel(ctx)
		defer cancel()
		calls := 0
		repo := s.TxReceiptLogRepo
		previous := repo.relational
		defer func() { repo.relational = previous }()
		repo.relational = reader(func(rctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			if calls++; calls == 2 {
				cancel()
				return nil, "", rctx.Err()
			}
			return s.QueryRows(rctx, spec)
		})
		heights, through, ok := s.HeightsWithTransactionType(cctx, 2, 0, 1100)
		assert.False(t, ok)
		assert.Nil(t, heights)
		assert.Zero(t, through)
		assert.Equal(t, 2, calls)
		assert.Zero(t, logs.Len(), "a cancelled caller is no failure")
	})

	t.Run("slow pages with a deadline", func(t *testing.T) {
		logs := observeLogs(t, s)
		// Budget is 2s / 4 = 500ms; page 1 runs fast, page 2 sleeps 600ms so
		// page 3 must not start, while the caller's deadline stays untouched.
		dctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		wantDeadline, _ := dctx.Deadline()
		calls := 0
		repo := s.TxReceiptLogRepo
		previous := repo.relational
		defer func() { repo.relational = previous }()
		repo.relational = reader(func(rctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			gotDeadline, hasDeadline := rctx.Deadline()
			assert.True(t, hasDeadline)
			assert.Equal(t, wantDeadline, gotDeadline, "do not derive an earlier deadline")
			if calls++; calls == 2 {
				time.Sleep(600 * time.Millisecond)
			}
			return s.QueryRows(rctx, spec)
		})
		heights, through, ok := s.HeightsWithTransactionType(dctx, 2, 0, 1100)
		assert.True(t, ok)
		assert.Equal(t, seq(0, 399), heights)
		assert.Equal(t, uint64(399), through)
		assert.Equal(t, 2, calls)
		assert.Zero(t, logs.Len())
	})

	t.Run("block with more than 200 matching transactions", func(t *testing.T) {
		big := newTestStore(t)
		many := make([]uint8, 250)
		for i := range many {
			many[i] = 3
		}
		many = append(many, 2)
		writeTypedBlocks(t, big, 10, func(h uint64) []uint8 {
			switch h {
			case 3, 8:
				return []uint8{3}
			case 5:
				return many
			}
			return []uint8{2}
		})
		calls := 0
		failPage := 0
		repo := big.TxReceiptLogRepo
		previous := repo.relational
		defer func() { repo.relational = previous }()
		repo.relational = reader(func(rctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			calls++
			if failPage > 0 && calls == failPage {
				return nil, "", &port.StoreError{Cause: errNoQuery}
			}
			return big.QueryRows(rctx, spec)
		})

		heights, through, ok := big.HeightsWithTransactionType(ctx, 3, 0, 10)
		require.True(t, ok)
		assert.Equal(t, []uint64{3, 5, 8}, heights)
		assert.Equal(t, uint64(10), through)
		assert.Equal(t, 2, calls, "page 2 skips the rest of block 5")

		calls = 0
		heights, through, ok = big.HeightsWithTransactionType(ctx, 3, 0, 5)
		require.True(t, ok)
		assert.Equal(t, []uint64{3, 5}, heights)
		assert.Equal(t, uint64(5), through)
		assert.Equal(t, 1, calls)

		// Page 1 ended inside block 5 and page 2 fails: block 5 is covered
		// completely and blocks 6..10 remain unknown.
		logs := observeLogs(t, big)
		calls, failPage = 0, 2
		heights, through, ok = big.HeightsWithTransactionType(ctx, 3, 0, 10)
		require.True(t, ok)
		assert.Equal(t, []uint64{3, 5}, heights)
		assert.Equal(t, uint64(5), through)
		assert.Equal(t, 2, calls)
		assert.Equal(t, 1, logs.Len())

		with, err := graphql.NewHandler(big, zap.NewNop())
		require.NoError(t, err)
		without, err := graphql.NewHandler(withoutHeights{big}, zap.NewNop())
		require.NoError(t, err)
		q := typeQuery(`pagination: {limit: 500}, filter: {type: 3, blockNumberFrom: "0", blockNumberTo: "10"}`)
		want := graphqlAnswer(t, without, q)
		assert.Contains(t, want, `"totalCount":252`)
		calls, failPage = 0, 2
		assert.Equal(t, want, graphqlAnswer(t, with, q))
		assert.Equal(t, 2, calls)
	})

	t.Run("no slot", func(t *testing.T) {
		logs := observeLogs(t, s)
		leave, err := s.gate.enter(ctx)
		require.NoError(t, err)
		defer leave()
		defer func() { assert.Zero(t, logs.Len(), "load is no failure") }()
		_, _, ok := read(3, 0, 1100)
		assert.False(t, ok)
	})

	t.Run("not filled", func(t *testing.T) {
		old := oldStore(t, newTestSchema(t), 3)
		_, _, ok := old.HeightsWithTransactionType(t.Context(), 0, 0, 3)
		assert.False(t, ok)
		fillAll(t, old, 1000)
		_, through, ok := old.HeightsWithTransactionType(t.Context(), 0, 0, 3)
		assert.True(t, ok)
		assert.Equal(t, uint64(3), through)
	})
}

// observeLogs collects what the store logs until the test ends.
func observeLogs(t *testing.T, s *Store) *observer.ObservedLogs {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	previous := s.logger
	s.logger = zap.New(core)
	t.Cleanup(func() { s.logger = previous })
	return logs
}

// withoutHeights is a store whose heights are never known.
type withoutHeights struct{ *Store }

func (withoutHeights) HeightsWithTransactionType(context.Context, int, uint64, uint64) ([]uint64, uint64, bool) {
	return nil, 0, false
}

// countedBlocks counts the block range reads of a store.
type countedBlocks struct {
	*Store
	chunks *[][2]uint64
}

func (c countedBlocks) GetBlocks(ctx context.Context, start, end uint64) ([]*model.Block, error) {
	*c.chunks = append(*c.chunks, [2]uint64{start, end})
	return c.Store.GetBlocks(ctx, start, end)
}

func graphqlAnswer(t *testing.T, h *graphql.Handler, q string) string {
	t.Helper()
	res := h.ExecuteQuery(q, nil)
	out, err := json.Marshal(res)
	require.NoError(t, err)
	return string(out)
}

func typeQuery(args string) string {
	return fmt.Sprintf(`{ transactions(%s) { totalCount scannedThrough pageInfo { hasNextPage hasPreviousPage startCursor endCursor } nodes { hash type blockNumber blockTimestamp } } }`, args)
}

// A type filter over a range reads the blocks that can hold the type only.
func TestGraphQLTransactionTypeStatements(t *testing.T) {
	seed := newTestStore(t)
	writeTypedBlocks(t, seed, 1100, func(h uint64) []uint8 {
		if h == 5 || h == 900 {
			return []uint8{0, 3}
		}
		return []uint8{2}
	})
	s, recorder := tracedStore(t, seed)
	var chunks [][2]uint64
	handler, err := graphql.NewHandler(countedBlocks{Store: s, chunks: &chunks}, zap.NewNop())
	require.NoError(t, err)
	queries := func(kind int) int {
		recorder.take()
		chunks = nil
		res := handler.ExecuteQuery(typeQuery(fmt.Sprintf(`filter: {type: %d, blockNumberFrom: "1", blockNumberTo: "1100"}`, kind)), nil)
		require.Empty(t, res.Errors)
		n := 0
		for _, sql := range recorder.take() {
			if statementKind(sql) == "transactions" {
				n++
			}
		}
		return n
	}
	assert.Equal(t, 1, queries(3))
	assert.Equal(t, [][2]uint64{{5, 5}, {900, 900}}, chunks, "rare type")
	assert.Equal(t, 1, queries(4))
	assert.Empty(t, chunks, "a type no block holds")
	assert.Equal(t, 5, queries(2))
	assert.Len(t, chunks, 18, "a common type reads as many chunks as the range has")

	// A block that cannot be decoded and holds no row of the type no longer
	// fails the list, inside a read of its chunk too; one that holds a row does.
	ask := typeQuery(`filter: {type: 0, blockNumberFrom: "1", blockNumberTo: "70"}`)
	writeTypedBlocks(t, seed, 70, func(h uint64) []uint8 {
		if h == 1 || h == 40 {
			return []uint8{0}
		}
		return []uint8{2}
	})
	want := graphqlAnswer(t, handler, ask)
	damage := func(h int) {
		_, err := seed.pool.Exec(t.Context(), "UPDATE blocks SET data = $1 WHERE number = $2", []byte("undecodable"), h)
		require.NoError(t, err)
	}
	damage(20)
	assert.Equal(t, want, graphqlAnswer(t, handler, ask))
	damage(40)
	assert.Contains(t, graphqlAnswer(t, handler, ask), `"errors"`)
}

// Every answer of a type filter is the same whether the heights are read or
// not: types, ranges (cut ones too), offsets and address filters.
func TestGraphQLTransactionTypeMatchesBlockScan(t *testing.T) {
	for seedNo, head := range map[uint64]uint64{1: 60, 2: 300, 3: 10_200} {
		t.Run(fmt.Sprintf("head %d", head), func(t *testing.T) {
			s := newTestStore(t)
			r := rand.New(rand.NewPCG(seedNo, 11)) //nolint:gosec // reproducible test data
			writeTypedBlocks(t, s, head, func(h uint64) []uint8 {
				// Mostly empty blocks on the long chain; type 1 is rare.
				if head > 1000 && h%97 != 0 && h != 3 && h != head {
					return nil
				}
				var kinds []uint8
				for range r.IntN(4) {
					kind := uint8(2)
					if r.IntN(20) == 0 {
						kind = 1
					} else if r.IntN(3) == 0 {
						kind = 0
					}
					kinds = append(kinds, kind)
				}
				return kinds
			})
			with, err := graphql.NewHandler(s, zap.NewNop())
			require.NoError(t, err)
			without, err := graphql.NewHandler(withoutHeights{s}, zap.NewNop())
			require.NoError(t, err)
			ranges := []string{`blockNumberFrom: "1"`, fmt.Sprintf(`blockNumberFrom: "3", blockNumberTo: "%d"`, head-1),
				fmt.Sprintf(`blockNumberTo: "%d"`, head/2), fmt.Sprintf(`blockNumberFrom: "%d", blockNumberTo: "%d"`, head, head+500),
				`blockNumberFrom: "70", blockNumberTo: "10"`}
			others := []string{"", `, from: "` + (common.Address{1}).Hex() + `"`, `, to: "` + (common.Address{2}).Hex() + `"`}
			matched := 0
			for _, kind := range []int{0, 1, 2, 3, 300, -1} {
				for _, rng := range ranges {
					for _, other := range others {
						for _, page := range []string{"", "pagination: {limit: 3, offset: 2}, ", "pagination: {limit: 1, offset: 5000}, "} {
							q := typeQuery(fmt.Sprintf("%sfilter: {type: %d, %s%s}", page, kind, rng, other))
							want := graphqlAnswer(t, without, q)
							require.Equal(t, want, graphqlAnswer(t, with, q), q)
							matched += len(want)
						}
					}
				}
			}
			assert.Positive(t, matched)
		})
	}

	t.Run("later page fails", func(t *testing.T) {
		s := newTestStore(t)
		r := rand.New(rand.NewPCG(7, 13)) //nolint:gosec // reproducible test data
		writeTypedBlocks(t, s, 300, func(h uint64) []uint8 {
			kinds := []uint8{2} // every block holds type 2 so ranges span more than one page
			for range r.IntN(3) {
				if r.IntN(4) == 0 {
					kinds = append(kinds, 1)
				} else {
					kinds = append(kinds, 0)
				}
			}
			return kinds
		})
		calls, failedPages := 0, 0
		repo := s.TxReceiptLogRepo
		previous := repo.relational
		defer func() { repo.relational = previous }()
		repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			if calls++; calls == 2 {
				failedPages++
				return nil, "", &port.StoreError{Cause: errNoQuery}
			}
			return s.QueryRows(ctx, spec)
		})
		with, err := graphql.NewHandler(s, zap.NewNop())
		require.NoError(t, err)
		without, err := graphql.NewHandler(withoutHeights{s}, zap.NewNop())
		require.NoError(t, err)
		ranges := []string{
			`blockNumberFrom: "0", blockNumberTo: "300"`,
			`blockNumberFrom: "5", blockNumberTo: "295"`,
			`blockNumberTo: "250"`,
		}
		for _, kind := range []int{0, 1, 2} {
			for _, rng := range ranges {
				for _, page := range []string{"", "pagination: {limit: 5, offset: 3}, "} {
					q := typeQuery(fmt.Sprintf("%sfilter: {type: %d, %s}", page, kind, rng))
					want := graphqlAnswer(t, without, q)
					calls = 0
					require.Equal(t, want, graphqlAnswer(t, with, q), q)
				}
			}
		}
		assert.Positive(t, failedPages, "at least one query reached and failed page 2")
	})
}

// Before, during and after the fill of the columns, and with a row that
// cannot be decoded, the answers are the same.
func TestFilterColumnsAnswersWhileFilling(t *testing.T) {
	s := newTestStore(t)
	writeTypedBlocks(t, s, 40, func(h uint64) []uint8 { return []uint8{uint8(h % 3), 2} })
	for h := uint64(0); h <= 40; h++ {
		for i := range 2 {
			hash := typedTx(h, i, 0, common.Address{}, common.Address{}).Hash
			require.NoError(t, s.SetReceipt(t.Context(), &model.Receipt{TxHash: hash, TxIndex: uint(i), BlockNumber: h,
				BlockHash: common.Hash{6, byte(h)}, Status: 1, GasUsed: 21000 + h, CumulativeGasUsed: 100000, Logs: []*model.Log{}}))
			require.NoError(t, s.AddTransactionToAddressIndex(t.Context(), listAddress, hash))
		}
	}
	gas := uint64(21030)
	filters := []*port.TransactionFilter{
		{ToBlock: math.MaxUint64, MinGasUsed: &gas},
		{ToBlock: math.MaxUint64, MaxValue: new(big.Int), MethodID: "0x00000000"},
		{ToBlock: math.MaxUint64, MaxGasUsed: &gas},
	}
	handler, err := graphql.NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	answers := func() []string {
		var out []string
		for _, f := range filters {
			got, _ := listPage(t, s, f, port.FirstPage(200))
			out = append(out, fmt.Sprint(got))
		}
		for kind := range 3 {
			out = append(out, graphqlAnswer(t, handler, typeQuery(fmt.Sprintf(`filter: {type: %d, blockNumberFrom: "1"}`, kind))))
		}
		return out
	}
	want := answers()

	forgetColumns(t, s, 40)
	s.filterComplete.Store(false)
	assert.Equal(t, want, answers(), "before")
	require.Equal(t, port.ColumnFillMore, fillStep(t, s, 10).State)
	assert.Equal(t, want, answers(), "during")
	fillAll(t, s, 10)
	requireComplete(t, s, true)
	assert.Equal(t, want, answers(), "after")

	// A receipt that cannot be decoded keeps the columns incomplete, so the
	// Go path still answers.
	forgetColumns(t, s, 40)
	s.filterComplete.Store(false)
	_, err = s.pool.Exec(t.Context(), `INSERT INTO receipts (tx_hash, block_number, tx_index, block_hash, status, data)
		VALUES ($1, 1, 9, $1, 1, $2)`, common.Hash{0xbd}.Bytes(), []byte("undecodable"))
	require.NoError(t, err)
	damaged := answers()
	last, _ := fillAll(t, s, 10)
	require.Equal(t, port.ColumnFillIncomplete, last.State)
	assert.Equal(t, damaged, answers(), "damaged")
	_, _, ok := s.HeightsWithTransactionType(t.Context(), 1, 0, 40)
	assert.False(t, ok)
}

// In execution mode a request reads in its snapshot, so a publication that
// commits while the snapshot is open is not visible inside it.
func TestTransactionTypeInExecutionMode(t *testing.T) {
	s, cfg, p := publicationFixture(t, 7)
	anchor, next := cfg.Anchor.Height, p.Ref.Height
	for _, h := range []uint64{anchor, next} {
		tx := typedTx(h, 0, 3, common.Address{1}, common.Address{2})
		b := &model.Block{Number: h, Hash: common.Hash{8, byte(h)}, Transactions: []*model.Transaction{tx}}
		insertList(t, s, b, []common.Hash{tx.Hash})
	}

	heights, through, ok := s.HeightsWithTransactionType(t.Context(), 3, 0, next+10)
	require.True(t, ok)
	assert.Equal(t, []uint64{anchor}, heights, "unpublished height is hidden")
	assert.Equal(t, next+10, through)

	require.NoError(t, s.ReadSnapshot(t.Context(), func(view context.Context) error {
		heights, through, ok := s.HeightsWithTransactionType(view, 3, 0, next+10)
		require.True(t, ok)
		assert.Equal(t, []uint64{anchor}, heights)
		assert.Equal(t, next+10, through)

		_, err := s.CommitExecution(t.Context(), p, func(context.Context) error { return nil }, func(context.Context) error { return nil })
		require.NoError(t, err)

		// A read that drops view (such as context.Background) sees next here.
		heights, through, ok = s.HeightsWithTransactionType(view, 3, 0, next+10)
		require.True(t, ok)
		assert.Equal(t, []uint64{anchor}, heights, "the snapshot keeps its visible height")
		assert.Equal(t, next+10, through)
		return nil
	}))

	heights, through, ok = s.HeightsWithTransactionType(t.Context(), 3, 0, next+10)
	require.True(t, ok)
	assert.Equal(t, []uint64{anchor, next}, heights, "a later read sees the published height")
	assert.Equal(t, next+10, through)
}
