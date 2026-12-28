package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// listStore is what the filtered address list reads of a store, and what
// fills it.
type listStore interface {
	SetBlock(ctx context.Context, b *model.Block) error
	SetReceipt(ctx context.Context, r *model.Receipt) error
	AddTransactionToAddressIndex(ctx context.Context, addr common.Address, txHash common.Hash) error
}

var listAddress = common.Address{0xa}

// seedAddressList writes the same random blocks into every store: listAddress
// sends to and receives from three accounts, creates contracts (no
// recipient), is listed in transactions it is neither side of (a fee payer),
// and some receipts are missing.
func seedAddressList(t *testing.T, seed uint64, blocks int, stores ...listStore) {
	t.Helper()
	ctx := context.Background()
	r := rand.New(rand.NewPCG(seed, 7)) //nolint:gosec // reproducible test data
	accounts := []common.Address{listAddress, {0xb}, {0xc}}
	for h := 1; h <= blocks; h++ {
		b := &model.Block{Number: uint64(h), Time: uint64(h), Hash: common.Hash{1, byte(h), byte(h >> 8)}}
		var receipts []*model.Receipt
		var listed []common.Hash
		for i := range r.IntN(4) {
			tx := &model.Transaction{Hash: common.Hash{2, byte(h), byte(h >> 8), byte(i)}, From: accounts[r.IntN(3)],
				Value: big.NewInt(int64(r.IntN(3))), Input: [][]byte{nil, {1, 2, 3, 4, 5}, {9, 9, 9, 9}}[r.IntN(3)],
				BlockHash: b.Hash, BlockNumber: uint64(h), Index: uint(i),
				Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}}
			if r.IntN(4) > 0 {
				tx.To = &accounts[r.IntN(3)]
			}
			b.Transactions = append(b.Transactions, tx)
			if tx.From == listAddress || (tx.To != nil && *tx.To == listAddress) || r.IntN(3) == 0 {
				listed = append(listed, tx.Hash)
			}
			if r.IntN(8) > 0 {
				receipts = append(receipts, &model.Receipt{TxHash: tx.Hash, TxIndex: uint(i), BlockHash: b.Hash,
					BlockNumber: uint64(h), Status: uint64(r.IntN(2)), GasUsed: uint64(21000 + r.IntN(2)), CumulativeGasUsed: 100000, Logs: []*model.Log{}})
			}
		}
		for _, s := range stores {
			require.NoError(t, s.SetBlock(ctx, b))
			for _, receipt := range receipts {
				require.NoError(t, s.SetReceipt(ctx, receipt))
			}
			for _, hash := range listed {
				require.NoError(t, s.AddTransactionToAddressIndex(ctx, listAddress, hash))
			}
		}
	}
}

// filterCase is one combination of the filter's parts.
type filterCase struct {
	name   string
	filter *port.TransactionFilter
}

// filterCases combines the parts SQL decides with each part only Go decides.
func filterCases() []filterCase {
	no, gas := false, uint64(21000)
	extras := []struct {
		name string
		set  func(f *port.TransactionFilter)
	}{
		{"", func(*port.TransactionFilter) {}},
		{"value", func(f *port.TransactionFilter) { f.MinValue = big.NewInt(1) }},
		{"method", func(f *port.TransactionFilter) { f.MethodID = "0x01020304" }},
		{"gas", func(f *port.TransactionFilter) { f.MaxGasUsed = &gas }},
		{"fee", func(f *port.TransactionFilter) { f.IsFeeDelegated = &no }},
	}
	// Around the seeded heights and around what a bigint column holds.
	fromBounds := []uint64{0, 9, math.MaxInt64 + 1}
	toBounds := []uint64{20, math.MaxInt64, math.MaxUint64 - 1, math.MaxUint64}
	var out []filterCase
	for _, side := range []port.TransactionType{port.TxTypeAll, port.TxTypeSent, port.TxTypeReceived} {
		for _, from := range fromBounds {
			for _, to := range toBounds {
				if from > to {
					continue
				}
				for _, success := range []bool{false, true} {
					for _, extra := range extras {
						f := &port.TransactionFilter{TxType: side, FromBlock: from, ToBlock: to, SuccessOnly: success}
						extra.set(f)
						out = append(out, filterCase{fmt.Sprintf("side %d from %d to %d success %v %s", side, from, to, success, extra.name), f})
					}
				}
			}
		}
	}
	return out
}

// reader stands in for the structured list queries.
type reader func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error)

func (r reader) QueryRows(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
	return r(ctx, spec)
}

var errNoQuery = errors.New("no structured query")

// wholeListReads is the address reads of s as they are without the SQL
// filter: its first query fails, so it reads the whole list.
func wholeListReads(s *Store) *AddressRepo {
	repo := *s.AddressRepo
	repo.relational = reader(func(context.Context, query.Spec) ([]port.RelationalRow, string, error) {
		return nil, "", errNoQuery
	})
	return &repo
}

type addressList interface {
	GetTransactionsByAddressFiltered(ctx context.Context, addr common.Address, filter *port.TransactionFilter, page port.Page) ([]*port.TransactionWithReceipt, string, error)
}

func listPage(t *testing.T, s addressList, f *port.TransactionFilter, page port.Page) ([]common.Hash, string) {
	t.Helper()
	items, next, err := s.GetTransactionsByAddressFiltered(t.Context(), listAddress, f, page)
	require.NoError(t, err)
	hashes := []common.Hash{}
	for _, item := range items {
		hashes = append(hashes, item.Transaction.Hash)
	}
	return hashes, next
}

// chain follows the cursors of the list, each page read by the next of
// readers in turn.
func chain(t *testing.T, f *port.TransactionFilter, limit int, readers ...addressList) []common.Hash {
	t.Helper()
	all := []common.Hash{}
	page := port.FirstPage(limit)
	for i := 0; ; i++ {
		require.Less(t, i, 1000, "the cursor does not advance")
		got, next := listPage(t, readers[i%len(readers)], f, page)
		all = append(all, got...)
		if next == "" {
			return all
		}
		require.Len(t, got, limit, "only a full page has a next one")
		page.After = next
	}
}

// Every combination of the filter's parts answers as Pebble and as the read of
// the whole list, over offsets, limits, page chains and cursors handed between
// the two reads.
func TestAddressFilterMatchesPebble(t *testing.T) {
	s := newTestStore(t)
	pebble, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = pebble.Close() })
	seedAddressList(t, 3, 30, s, pebble)

	// Every query of the narrowed read succeeds, so it is that read which is
	// compared.
	queries := 0
	narrowed := *s.AddressRepo
	narrowed.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
		queries++
		rows, next, err := s.QueryRows(ctx, spec)
		require.NoError(t, err)
		return rows, next, nil
	})
	whole := wholeListReads(s)

	matched := 0
	limits := []int{1, 2, 5, 13}
	for i, c := range filterCases() {
		want, _ := listPage(t, pebble, c.filter, port.FirstPage(1000))
		got, next := listPage(t, &narrowed, c.filter, port.FirstPage(1000))
		require.Equal(t, want, got, c.name)
		require.Empty(t, next, c.name)
		matched += len(want)

		limit := limits[i%len(limits)]
		offset := i%7 + 1
		page, _ := listPage(t, &narrowed, c.filter, port.Page{Limit: limit, Offset: offset})
		require.Equal(t, want[min(offset, len(want)):min(offset+limit, len(want))], page, "%s offset %d limit %d", c.name, offset, limit)

		if i%7 != 0 {
			continue
		}
		require.Equal(t, want, chain(t, c.filter, limit, &narrowed), "%s limit %d", c.name, limit)
		require.Equal(t, want, chain(t, c.filter, limit, &narrowed, whole), "%s limit %d, narrowed first", c.name, limit)
		require.Equal(t, want, chain(t, c.filter, limit, whole, &narrowed), "%s limit %d, whole list first", c.name, limit)
	}
	// Both bounds are inclusive, at every seeded height.
	atHeight := 0
	for h := uint64(1); h <= 30; h++ {
		f := &port.TransactionFilter{FromBlock: h, ToBlock: h}
		want, _ := listPage(t, pebble, f, port.FirstPage(1000))
		got, _ := listPage(t, &narrowed, f, port.FirstPage(1000))
		require.Equal(t, want, got, "block %d", h)
		atHeight += len(want)
	}
	assert.Positive(t, matched)
	assert.Positive(t, atHeight)
	assert.Positive(t, queries)
}

// A list of more candidates than one query may return is read whole.
func TestAddressFilterManyCandidates(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const n = 450
	b := &model.Block{Number: 1, Time: 1, Hash: common.Hash{1}}
	var want []common.Hash
	for i := range n {
		tx := &model.Transaction{Hash: common.Hash{3, byte(i), byte(i >> 8)}, From: listAddress, Value: new(big.Int),
			BlockHash: b.Hash, BlockNumber: 1, Index: uint(i),
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}}
		b.Transactions = append(b.Transactions, tx)
		want = append(want, tx.Hash)
	}
	require.NoError(t, s.SetBlock(ctx, b))
	for _, h := range want {
		require.NoError(t, s.AddTransactionToAddressIndex(ctx, listAddress, h))
	}
	var sizes []int
	repo := *s.AddressRepo
	repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
		rows, next, err := s.QueryRows(ctx, spec)
		require.NoError(t, err)
		sizes = append(sizes, len(rows))
		return rows, next, nil
	})
	sent := &port.TransactionFilter{TxType: port.TxTypeSent, ToBlock: math.MaxUint64}
	got, next := listPage(t, &repo, sent, port.FirstPage(500))
	assert.Equal(t, want, got)
	assert.Empty(t, next)
	assert.Equal(t, []int{200, 200, 50}, sizes)

	got, next = listPage(t, &repo, sent, port.Page{Limit: 10, Offset: 300})
	assert.Equal(t, want[300:310], got)
	assert.NotEmpty(t, next)

	// Go rejects every candidate the query lets through.
	gas := *sent
	gas.MethodID = "0x01020304"
	got, next = listPage(t, &repo, &gas, port.FirstPage(10))
	assert.Empty(t, got)
	assert.Empty(t, next)
}

// A query that fails or runs out of time in the middle of a list changes no
// answer: the request reads the rest of the list without it, and asks no
// more.
func TestAddressFilterFallsBack(t *testing.T) {
	s, cfg := executionFixture(t)
	require.NoError(t, s.InitExecution(t.Context(), cfg))
	plain := newTestStore(t)
	// The list of an execution store holds only published blocks, block 0 here.
	seedOneBlock := func(store *Store, number uint64) {
		b := &model.Block{Number: number, Hash: common.Hash(cfg.Anchor.Hash), StateRoot: common.Hash(cfg.AnchorRoot)}
		var hashes []common.Hash
		for i := range 60 {
			tx := &model.Transaction{Hash: common.Hash{4, byte(i)}, From: listAddress, Value: big.NewInt(int64(i % 4)),
				BlockHash: b.Hash, BlockNumber: number, Index: uint(i),
				Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}}
			b.Transactions = append(b.Transactions, tx)
			hashes = append(hashes, tx.Hash)
		}
		insertList(t, store, b, hashes)
	}
	seedOneBlock(s, 0)
	seedOneBlock(plain, 0)
	filter := &port.TransactionFilter{TxType: port.TxTypeSent, ToBlock: math.MaxUint64, MinValue: big.NewInt(3)}

	failures := map[string]func(t *testing.T, store *Store, ctx context.Context, spec query.Spec) error{
		"failure": func(*testing.T, *Store, context.Context, query.Spec) error {
			return &port.StoreError{Cause: errNoQuery}
		},
		// A statement that the server ends. It reads a table the list does
		// not, which a snapshot has not locked yet.
		"timeout": func(t *testing.T, store *Store, ctx context.Context, _ query.Spec) error {
			unlock := lockTable(t, store, "logs")
			defer unlock()
			short, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
			defer cancel()
			_, _, err := store.QueryRows(short, query.Spec{Root: "logs", Select: []query.Ref{ref("logs", "block_number")},
				OrderBy: []query.Order{{Column: ref("logs", "block_number")}, {Column: ref("logs", "tx_index")},
					{Column: ref("logs", "log_index")}}, Limit: 1})
			assert.ErrorIs(t, err, port.ErrQueryTimeout)
			return err
		},
	}
	for name, fail := range failures {
		for _, store := range []*Store{plain, s} {
			snapshot := store == s
			t.Run(fmt.Sprintf("%s in a snapshot %v", name, snapshot), func(t *testing.T) {
				want, wantNext := listPage(t, wholeListReads(store), filter, port.FirstPage(12))
				require.Len(t, want, 12)
				run := func(ctx context.Context) error {
					calls := 0
					repo := *store.AddressRepo
					// The value is left to Go, so that the page takes two queries.
					repo.columns = unfilledState{}
					repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
						if calls++; calls == 2 {
							return nil, "", fail(t, store, ctx, spec)
						}
						return store.QueryRows(ctx, spec)
					})
					items, next, err := repo.GetTransactionsByAddressFiltered(ctx, listAddress, filter, port.FirstPage(12))
					require.NoError(t, err)
					var got []common.Hash
					for _, item := range items {
						got = append(got, item.Transaction.Hash)
					}
					assert.Equal(t, want, got)
					assert.Equal(t, wantNext, next)
					assert.Equal(t, 2, calls, "one failed query ends the queries of the request")
					return nil
				}
				if snapshot {
					require.NoError(t, store.ReadSnapshot(t.Context(), run))
				} else {
					require.NoError(t, run(t.Context()))
				}
			})
		}
	}

	t.Run("no slot", func(t *testing.T) {
		want, wantNext := listPage(t, wholeListReads(plain), filter, port.FirstPage(12))
		read := func(ctx context.Context) {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			items, next, err := plain.GetTransactionsByAddressFiltered(ctx, listAddress, filter, port.FirstPage(12))
			require.NoError(t, err)
			var got []common.Hash
			for _, item := range items {
				got = append(got, item.Transaction.Hash)
			}
			assert.Equal(t, want, got)
			assert.Equal(t, wantNext, next)
		}
		leave, err := plain.gate.enter(t.Context())
		require.NoError(t, err)
		read(t.Context())
		leave()

		// Every connection but the reader the API reserved is taken: the
		// whole list is read through that one.
		lease, err := plain.ReserveQueryReader(t.Context())
		require.NoError(t, err)
		defer lease.Close()
		for range plain.pool.Config().MaxConns - 1 {
			conn, err := plain.pool.Acquire(t.Context())
			require.NoError(t, err)
			defer conn.Release()
		}
		read(lease.Context(t.Context()))
		assert.Empty(t, plain.gate)
	})

	// A slow query leaves the caller time to read the whole list.
	t.Run("deadline", func(t *testing.T) {
		unlock := lockTable(t, plain, "logs")
		defer unlock()
		ctx, cancel := context.WithTimeout(t.Context(), 800*time.Millisecond)
		defer cancel()
		_, _, err := plain.AddressRepo.relational.QueryRows(ctx, query.Spec{Root: "logs", Select: []query.Ref{ref("logs", "block_number")},
			OrderBy: []query.Order{{Column: ref("logs", "block_number")}, {Column: ref("logs", "tx_index")},
				{Column: ref("logs", "log_index")}}, Limit: 1})
		require.ErrorIs(t, err, port.ErrQueryTimeout)
		deadline, _ := ctx.Deadline()
		assert.Greater(t, time.Until(deadline), 250*time.Millisecond)
	})

	t.Run("context ends", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls := 0
		repo := *plain.AddressRepo
		repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			calls++
			cancel()
			return plain.QueryRows(ctx, spec)
		})
		items, _, err := repo.GetTransactionsByAddressFiltered(ctx, listAddress, filter, port.FirstPage(12))
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, items)
		assert.Equal(t, 1, calls)
	})
}

// insertList writes a block's transactions and their list entries, past the
// guards an execution store puts on its writers.
func insertList(t *testing.T, s *Store, b *model.Block, listed []common.Hash) {
	t.Helper()
	for i, tx := range b.Transactions {
		data, err := model.EncodeTransaction(tx)
		require.NoError(t, err)
		var to []byte
		if tx.To != nil {
			to = tx.To.Bytes()
		}
		kind, value, selector := transactionFilterColumns(tx)
		_, err = s.pool.Exec(t.Context(), `INSERT INTO transactions (hash, block_number, tx_index, block_hash, from_addr, to_addr, data, tx_type, value, method_selector)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`, tx.Hash.Bytes(), int64(b.Number), i, b.Hash.Bytes(), tx.From.Bytes(), to, data,
			kind, value, selector)
		require.NoError(t, err)
	}
	for _, h := range listed {
		_, err := s.pool.Exec(t.Context(), "INSERT INTO address_transactions (address, tx_hash) VALUES ($1, $2)", listAddress.Bytes(), h.Bytes())
		require.NoError(t, err)
	}
}

// In execution mode the narrowed list shows published transactions only.
func TestAddressFilterShowsPublishedRows(t *testing.T) {
	s, cfg, p := publicationFixture(t, 7)
	var hashes []common.Hash
	for _, number := range []uint64{cfg.Anchor.Height, p.Ref.Height} {
		tx := &model.Transaction{Hash: common.Hash{5, byte(number)}, From: listAddress, Value: new(big.Int), BlockNumber: number,
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}}
		hashes = append(hashes, tx.Hash)
		insertList(t, s, &model.Block{Number: number, Transactions: []*model.Transaction{tx}}, []common.Hash{tx.Hash})
	}
	filter := &port.TransactionFilter{TxType: port.TxTypeSent, ToBlock: math.MaxUint64}
	read := func(ctx context.Context) []common.Hash {
		items, next, err := s.GetTransactionsByAddressFiltered(ctx, listAddress, filter, port.FirstPage(10))
		require.NoError(t, err)
		assert.Empty(t, next)
		var out []common.Hash
		for _, item := range items {
			out = append(out, item.Transaction.Hash)
		}
		return out
	}
	assert.Equal(t, hashes[:1], read(t.Context()))
	require.NoError(t, s.ReadSnapshot(t.Context(), func(view context.Context) error {
		assert.Equal(t, hashes[:1], read(view))
		return nil
	}))
	_, err := s.CommitExecution(t.Context(), p, func(context.Context) error { return nil }, func(context.Context) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, hashes, read(t.Context()))
}
