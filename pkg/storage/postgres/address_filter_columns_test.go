package postgres

import (
	"context"
	"math"
	"math/big"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// seedColumnBoundaries stores one transaction of listAddress per value of
// each part a column decides, a contract creation and a missing receipt.
func seedColumnBoundaries(t *testing.T, stores ...listStore) {
	t.Helper()
	ctx := context.Background()
	maxValue := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	values := []*big.Int{nil, new(big.Int), big.NewInt(1), big.NewInt(2), new(big.Int).Sub(maxValue, big.NewInt(1)), maxValue}
	inputs := [][]byte{nil, {0xab, 0xcd, 0xef}, {0xab, 0xcd, 0xef, 0x01}, {0xab, 0xcd, 0xef, 0x01, 0x02}, {0xab, 0xcd, 0xef, 0x02}, {0, 0, 0, 0}}
	gases := []uint64{0, 1, 21000, math.MaxInt64, math.MaxInt64 + 1, math.MaxUint64 - 1, math.MaxUint64}
	const n = 14
	b := &model.Block{Number: 1, Time: 1, Hash: common.Hash{1}}
	for i := range n {
		tx := &model.Transaction{Hash: common.Hash{5, byte(i)}, From: listAddress, To: &common.Address{0xb},
			Value: values[i%len(values)], Input: inputs[i%len(inputs)], BlockHash: b.Hash, BlockNumber: 1, Index: uint(i),
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}}
		if i%5 == 3 {
			tx.To = nil // a contract creation
		}
		b.Transactions = append(b.Transactions, tx)
	}
	for _, s := range stores {
		require.NoError(t, s.SetBlock(ctx, b))
		for i, tx := range b.Transactions {
			require.NoError(t, s.AddTransactionToAddressIndex(ctx, listAddress, tx.Hash))
			if i == 9 {
				continue // no receipt
			}
			require.NoError(t, s.SetReceipt(ctx, &model.Receipt{TxHash: tx.Hash, TxIndex: uint(i), BlockHash: b.Hash,
				BlockNumber: 1, Status: 1, GasUsed: gases[i%len(gases)], CumulativeGasUsed: math.MaxUint64, Logs: []*model.Log{}}))
		}
	}
}

func columnFilters() map[string]*port.TransactionFilter {
	maxValue := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	out := map[string]*port.TransactionFilter{}
	add := func(name string, set func(f *port.TransactionFilter)) {
		f := &port.TransactionFilter{TxType: port.TxTypeSent, ToBlock: math.MaxUint64}
		set(f)
		out[name] = f
	}
	for _, v := range []*big.Int{new(big.Int), big.NewInt(1), big.NewInt(2), maxValue, new(big.Int).Lsh(big.NewInt(1), 256)} {
		add("min value "+v.String(), func(f *port.TransactionFilter) { f.MinValue = v })
		add("max value "+v.String(), func(f *port.TransactionFilter) { f.MaxValue = v })
	}
	for _, m := range []string{"0xabcdef01", "0xABCDEF01", "0XaBcDeF01", "0xabcdef02", "0x00000000", "0xabcdef", "0xabcdef0102",
		"abcdef01", "0xabcdefgh", "00abcdef01"} {
		add("method "+m, func(f *port.TransactionFilter) { f.MethodID = m })
	}
	for _, g := range []uint64{0, 1, 21000, math.MaxInt64, math.MaxInt64 + 1, math.MaxUint64} {
		add("min gas "+big.NewInt(0).SetUint64(g).String(), func(f *port.TransactionFilter) { f.MinGasUsed = &g })
		add("max gas "+big.NewInt(0).SetUint64(g).String(), func(f *port.TransactionFilter) { f.MaxGasUsed = &g })
	}
	gas, low := uint64(21000), uint64(1)
	add("all parts", func(f *port.TransactionFilter) {
		f.SuccessOnly, f.FromBlock, f.ToBlock = true, 1, 1
		f.MinValue, f.MaxValue, f.MethodID = big.NewInt(1), maxValue, "0xabcdef01"
		f.MinGasUsed, f.MaxGasUsed = &low, &gas
	})
	add("either side", func(f *port.TransactionFilter) { f.TxType, f.MinValue = port.TxTypeAll, big.NewInt(2) })
	return out
}

// The column parts answer as Pebble and as the read of the whole list, and
// the candidates SQL lets through are exactly the matches, except for what
// SQL leaves to Go.
func TestAddressFilterColumnsMatchPebble(t *testing.T) {
	s := newTestStore(t)
	pebble, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = pebble.Close() })
	seedColumnBoundaries(t, s, pebble)

	var candidates []common.Hash
	repo := *s.AddressRepo
	repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
		rows, next, err := s.QueryRows(ctx, spec)
		require.NoError(t, err)
		for _, row := range rows {
			candidates = append(candidates, common.BytesToHash(row[1].Bytes))
		}
		return rows, next, nil
	})
	sentAll, _ := listPage(t, pebble, &port.TransactionFilter{TxType: port.TxTypeSent, ToBlock: math.MaxUint64}, port.FirstPage(100))
	require.Len(t, sentAll, 14)
	goOnly := []string{"min value 115792089237316195423570985008687907853269984665640564039457584007913129639936",
		"max value 115792089237316195423570985008687907853269984665640564039457584007913129639936",
		"method 0xabcdef", "method 0xabcdef0102", "method abcdef01", "method 0xabcdefgh", "method 00abcdef01"}
	for name, f := range columnFilters() {
		t.Run(name, func(t *testing.T) {
			want, _ := listPage(t, pebble, f, port.FirstPage(100))
			candidates = []common.Hash{}
			got, _ := listPage(t, &repo, f, port.FirstPage(100))
			assert.Equal(t, want, got)
			whole, _ := listPage(t, wholeListReads(s), f, port.FirstPage(100))
			assert.Equal(t, want, whole)
			if slices.Contains(goOnly, name) {
				assert.Equal(t, sentAll, candidates, "left to Go")
			} else {
				assert.Equal(t, want, candidates)
			}
		})
	}
}

// Until the columns are filled, or when the question fails, the column parts
// are left to Go and the others still narrow.
func TestAddressFilterColumnsNotFilled(t *testing.T) {
	s := newTestStore(t)
	seedColumnBoundaries(t, s)
	filter := &port.TransactionFilter{TxType: port.TxTypeSent, ToBlock: math.MaxUint64, MinValue: big.NewInt(2)}
	want, _ := listPage(t, s, filter, port.FirstPage(100))
	require.NotEmpty(t, want)
	forgetColumns(t, s, 1)
	s.filterComplete.Store(false) // the store saw them filled above

	gas := uint64(1)
	partial := map[string]*port.TransactionFilter{
		"min value":   filter,
		"max value":   {TxType: port.TxTypeSent, ToBlock: math.MaxUint64, MaxValue: big.NewInt(2)},
		"method":      {TxType: port.TxTypeSent, ToBlock: math.MaxUint64, MethodID: "0xabcdef01"},
		"minimum gas": {TxType: port.TxTypeSent, ToBlock: math.MaxUint64, MinGasUsed: &gas},
		"maximum gas": {TxType: port.TxTypeSent, ToBlock: math.MaxUint64, MaxGasUsed: &gas},
	}
	run := func(state filterColumnState, filter *port.TransactionFilter, want []common.Hash) []query.Spec {
		var specs []query.Spec
		repo := *s.AddressRepo
		repo.columns = state
		repo.relational = reader(func(ctx context.Context, spec query.Spec) ([]port.RelationalRow, string, error) {
			specs = append(specs, spec)
			return s.QueryRows(ctx, spec)
		})
		got, _ := listPage(t, &repo, filter, port.FirstPage(100))
		assert.Equal(t, want, got)
		return specs
	}
	for name, state := range map[string]filterColumnState{"not filled": s.TxReceiptLogRepo, "no answer": failingState{}} {
		for part, f := range partial {
			t.Run(name+" "+part, func(t *testing.T) {
				wanted, _ := listPage(t, wholeListReads(s), f, port.FirstPage(100))
				require.NotEmpty(t, wanted)
				specs := run(state, f, wanted)
				require.Len(t, specs, 1)
				for _, condition := range specs[0].Filters {
					assert.NotContains(t, []string{"value", "method_selector", "gas_used"}, condition.Column.Column)
				}
			})
		}
	}
}

// unfilledState leaves the column parts to Go.
type unfilledState struct{}

func (unfilledState) FilterColumnsComplete(context.Context) (bool, error) { return false, nil }

type failingState struct{}

func (failingState) FilterColumnsComplete(context.Context) (bool, error) {
	return false, &port.StoreError{Cause: errNoQuery}
}
