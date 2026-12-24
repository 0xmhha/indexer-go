package history

import (
	"context"
	"errors"
	"math/big"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

var listOwner = common.Address{1}

// listStore is an address list of n transactions whose batch reads behave as
// port.Reader says, with faults injected per entry.
type listStore struct {
	port.BlockReader
	n              int
	txErr, rcptErr map[int]error
	batchErr       error // fails GetTransactions as a whole

	groups []int // entries asked for, per group
	single int   // single reads
}

func listHash(i int) common.Hash { return common.BigToHash(big.NewInt(int64(i + 1))) }

func listIndex(h common.Hash) int { return int(h.Big().Int64()) - 1 }

func (s *listStore) tx(i int) (*model.Transaction, *port.TxLocation, error) {
	if err := s.txErr[i]; err != nil {
		return nil, nil, err
	}
	// Every tenth entry is a transaction to the owner; the others are sent.
	from, to := listOwner, common.Address{2}
	if i%10 == 0 {
		from, to = to, from
	}
	return &model.Transaction{Hash: listHash(i), From: from, To: &to}, &port.TxLocation{BlockHeight: uint64(i)}, nil
}

func (s *listStore) GetTransaction(_ context.Context, h common.Hash) (*model.Transaction, *port.TxLocation, error) {
	s.single++
	return s.tx(listIndex(h))
}

func (s *listStore) GetTransactions(_ context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	txs, locations := make([]*model.Transaction, len(hashes)), make([]*port.TxLocation, len(hashes))
	if s.batchErr != nil {
		return txs, locations, s.batchErr
	}
	var first error
	for i, h := range hashes {
		tx, location, err := s.tx(listIndex(h))
		if err != nil && first == nil {
			first = err
		}
		txs[i], locations[i] = tx, location
	}
	return txs, locations, first
}

func (s *listStore) GetReceipt(_ context.Context, h common.Hash) (*model.Receipt, error) {
	s.single++
	if err := s.rcptErr[listIndex(h)]; err != nil {
		return nil, err
	}
	return &model.Receipt{TxHash: h, Status: model.ReceiptStatusSuccessful}, nil
}

func (s *listStore) GetReceipts(_ context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	out := make([]*model.Receipt, len(hashes))
	var first error
	for i, h := range hashes {
		if err := s.rcptErr[listIndex(h)]; err != nil {
			if first == nil || (errors.Is(first, port.ErrNotFound) && !errors.Is(err, port.ErrNotFound)) {
				first = err
			}
			continue
		}
		out[i] = &model.Receipt{TxHash: h, Status: model.ReceiptStatusSuccessful}
	}
	return out, first
}

// entries lists the store's entries after position after.
func (s *listStore) entries(after int) AddressEntries {
	return func(_ context.Context, n int) ([]AddressEntry, bool, error) {
		s.groups = append(s.groups, n)
		var out []AddressEntry
		for ; after < s.n && len(out) < n; after++ {
			out = append(out, AddressEntry{Position: strconv.Itoa(after + 1), Hash: listHash(after)})
		}
		return out, after < s.n, nil
	}
}

func (s *listStore) page(ctx context.Context, txType port.TransactionType, skip, limit int) ([]*port.TransactionWithReceipt, string, error) {
	filter := port.DefaultTransactionFilter()
	filter.TxType = txType
	return AddressTransactionPage(ctx, s, listOwner, filter, skip, limit, s.entries(0))
}

func pageHeights(items []*port.TransactionWithReceipt) []uint64 {
	var out []uint64
	for _, m := range items {
		out = append(out, m.Location.BlockHeight)
	}
	return out
}

func TestAddressTransactionPageGroups(t *testing.T) {
	ctx := context.Background()

	t.Run("reads what the page needs when every entry matches", func(t *testing.T) {
		s := &listStore{n: 2000}
		got, resume, err := s.page(ctx, port.TxTypeAll, 0, 50)
		require.NoError(t, err)
		assert.Len(t, got, 50)
		assert.Equal(t, "50", resume)
		assert.Equal(t, []int{51}, s.groups)
		assert.Zero(t, s.single)
	})

	t.Run("an offset is read in bounded groups without overshooting", func(t *testing.T) {
		s := &listStore{n: 2000}
		got, _, err := s.page(ctx, port.TxTypeAll, 600, 10)
		require.NoError(t, err)
		require.Len(t, got, 10)
		assert.Equal(t, uint64(600), got[0].Location.BlockHeight)
		assert.Equal(t, []int{256, 256, 99}, s.groups)
	})

	t.Run("a selective filter continues group by group", func(t *testing.T) {
		s := &listStore{n: 2000}
		got, resume, err := s.page(ctx, port.TxTypeReceived, 1, 100)
		require.NoError(t, err)
		require.Len(t, got, 100)
		assert.Equal(t, uint64(10), got[0].Location.BlockHeight)
		assert.Equal(t, "1001", resume) // entry 1000 is the last one returned
		assert.Equal(t, []int{102, 204, 256, 256, 256}, s.groups)
	})

	t.Run("the list ends", func(t *testing.T) {
		s := &listStore{n: 25}
		got, resume, err := s.page(ctx, port.TxTypeReceived, 0, 50)
		require.NoError(t, err)
		assert.Equal(t, []uint64{0, 10, 20}, pageHeights(got))
		assert.Empty(t, resume)
	})
}

func TestAddressTransactionPageErrors(t *testing.T) {
	ctx := context.Background()
	broken := errors.New("record does not decode")

	for name, fault := range map[string]func(s *listStore, i int){
		"transaction": func(s *listStore, i int) { s.txErr = map[int]error{i: broken} },
		"receipt":     func(s *listStore, i int) { s.rcptErr = map[int]error{i: broken} },
	} {
		t.Run(name, func(t *testing.T) {
			// The page of 3 needs entries 0..3: a fault after them is not met.
			s := &listStore{n: 500}
			fault(s, 100)
			got, resume, err := s.page(ctx, port.TxTypeSent, 0, 3)
			require.NoError(t, err)
			assert.Equal(t, []uint64{1, 2, 3}, pageHeights(got))
			assert.Equal(t, "4", resume)

			_, _, err = s.page(ctx, port.TxTypeSent, 0, 200)
			assert.ErrorIs(t, err, broken)
			assert.ErrorContains(t, err, "failed to get "+name)
		})
	}

	t.Run("a missing transaction does not match and a missing receipt is nil", func(t *testing.T) {
		s := &listStore{n: 4, txErr: map[int]error{1: port.ErrNotFound}, rcptErr: map[int]error{2: port.ErrNotFound}}
		got, _, err := s.page(ctx, port.TxTypeSent, 0, 10)
		require.NoError(t, err)
		require.Equal(t, []uint64{2, 3}, pageHeights(got))
		assert.Nil(t, got[0].Receipt)
		assert.NotNil(t, got[1].Receipt)
		assert.Equal(t, 1, s.single, "only the missing transaction is read alone")
	})

	lost := &port.StoreError{Cause: errors.New("connection lost")}

	t.Run("a failed batch does not change the page", func(t *testing.T) {
		s := &listStore{n: 500, batchErr: lost}
		got, resume, err := s.page(ctx, port.TxTypeSent, 0, 3)
		require.NoError(t, err)
		assert.Equal(t, []uint64{1, 2, 3}, pageHeights(got))
		assert.Equal(t, "4", resume)
	})

	t.Run("an outage fails on the first single read", func(t *testing.T) {
		s := &listStore{n: 500, batchErr: lost, txErr: map[int]error{}}
		for i := 0; i < s.n; i++ {
			s.txErr[i] = lost
		}
		_, _, err := s.page(ctx, port.TxTypeAll, 0, 50)
		assert.ErrorIs(t, err, lost)
		assert.ErrorContains(t, err, "failed to get transaction")
		assert.Equal(t, 1, s.single)
	})

	t.Run("the scan stops when the context ends", func(t *testing.T) {
		s := &listStore{n: 100000}
		ctx, cancel := context.WithCancel(ctx)
		read := s.entries(0)
		filter := port.DefaultTransactionFilter()
		filter.FromBlock = 1 << 40 // nothing matches
		_, _, err := AddressTransactionPage(ctx, s, listOwner, filter, 0, 10,
			func(ctx context.Context, n int) ([]AddressEntry, bool, error) {
				if len(s.groups) == 2 {
					cancel()
				}
				return read(ctx, n)
			})
		assert.ErrorIs(t, err, context.Canceled)
		assert.Len(t, s.groups, 3)
	})
}
