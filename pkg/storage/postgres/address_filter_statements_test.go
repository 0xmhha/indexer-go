package postgres

import (
	"context"
	"math/big"
	"strings"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// sqlRecorder keeps the statements a store sends, transaction control
// included.
type sqlRecorder struct {
	mu  sync.Mutex
	sql []string
}

func (r *sqlRecorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sql = append(r.sql, data.SQL)
	return ctx
}

func (r *sqlRecorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (r *sqlRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.sql
	r.sql = nil
	return out
}

// statementKind names the statements of a filtered address list.
func statementKind(sql string) string {
	switch {
	case sql == "SELECT id, tx_hash FROM address_transactions WHERE address = $1 AND id > $2 ORDER BY id LIMIT $3":
		return "list"
	case strings.Contains(sql, `FROM "address_transactions"`):
		if strings.Contains(sql, `"exec_visible_receipts"`) {
			return "narrowed+receipts"
		}
		return "narrowed"
	case strings.HasPrefix(sql, "begin"):
		return "begin"
	case strings.Contains(sql, "statement_timeout"):
		return "limit"
	case sql == "rollback":
		return "rollback"
	case strings.Contains(sql, "exec_visible_transactions"):
		return "transactions"
	case strings.Contains(sql, "exec_visible_receipts"):
		return "receipts"
	}
	return sql
}

// sentStatement is the candidate query of the direction "sent": the columns
// and values are bound, and the position is a condition on the entry id.
const sentStatement = `SELECT "address_transactions"."id", "address_transactions"."tx_hash", "address_transactions"."id"` +
	` FROM "address_transactions" AS "address_transactions"` +
	` JOIN "exec_visible_transactions" AS "transactions" ON "address_transactions"."tx_hash" = "transactions"."hash"` +
	` WHERE "address_transactions"."address" = $1 AND "address_transactions"."id" >= $2 AND "transactions"."from_addr" = $3` +
	` ORDER BY "address_transactions"."id" LIMIT $4`

// A filter SQL can decide part of costs the narrowed query in a read-only
// transaction of its own; every other filter keeps the three statements of
// the whole list.
func TestAddressFilterStatements(t *testing.T) {
	ctx := context.Background()
	seed := newTestStore(t)
	addr := common.Address{1}
	b := &model.Block{Number: 5, Time: 5, Hash: common.Hash{5}}
	for i := range 4 {
		from, to := addr, common.Address{2}
		if i%2 == 1 {
			from, to = to, from
		}
		b.Transactions = append(b.Transactions, &model.Transaction{Hash: common.Hash{9, byte(i)}, From: from, To: &to,
			Value: big.NewInt(int64(i)), Input: []byte{0, 0, 0, 0}, BlockHash: b.Hash, BlockNumber: 5, Index: uint(i),
			Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}})
	}
	require.NoError(t, seed.SetBlock(ctx, b))
	for i, tx := range b.Transactions {
		require.NoError(t, seed.SetReceipt(ctx, &model.Receipt{TxHash: tx.Hash, TxIndex: uint(i), BlockHash: b.Hash,
			BlockNumber: 5, Status: 1, GasUsed: 1, CumulativeGasUsed: 4, Logs: []*model.Log{}}))
		require.NoError(t, seed.AddTransactionToAddressIndex(ctx, addr, tx.Hash))
	}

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

	// The first request that filters on a column asks once whether the
	// columns are filled.
	valued := port.DefaultTransactionFilter()
	valued.MinValue = big.NewInt(1)
	for _, want := range []int{1, 0} {
		recorder.take()
		_, _, err := s.GetTransactionsByAddressFiltered(ctx, addr, valued, port.FirstPage(10))
		require.NoError(t, err)
		asked := 0
		for _, sql := range recorder.take() {
			if strings.Contains(sql, "FROM meta") {
				asked++
			}
		}
		assert.Equal(t, want, asked)
	}

	whole := []string{"list", "transactions", "receipts"}
	narrowed := []string{"begin", "limit", "narrowed", "rollback", "transactions", "receipts"}
	success := []string{"begin", "limit", "narrowed+receipts", "rollback", "transactions", "receipts"}
	no, gas := false, uint64(1)
	for name, c := range map[string]struct {
		set  func(f *port.TransactionFilter)
		want []string
	}{
		"default":            {func(*port.TransactionFilter) {}, whole},
		"minimum value":      {func(f *port.TransactionFilter) { f.MinValue = big.NewInt(1) }, narrowed},
		"maximum value":      {func(f *port.TransactionFilter) { f.MaxValue = big.NewInt(9) }, narrowed},
		"oversized value":    {func(f *port.TransactionFilter) { f.MaxValue = new(big.Int).Lsh(big.NewInt(1), 256) }, whole},
		"method":             {func(f *port.TransactionFilter) { f.MethodID = "0x00000000" }, narrowed},
		"no such method":     {func(f *port.TransactionFilter) { f.MethodID = "0x0000" }, whole},
		"minimum gas":        {func(f *port.TransactionFilter) { f.MinGasUsed = &gas }, success},
		"maximum gas":        {func(f *port.TransactionFilter) { f.MaxGasUsed = &gas }, success},
		"fee delegation":     {func(f *port.TransactionFilter) { f.IsFeeDelegated = &no }, whole},
		"unbounded to block": {func(f *port.TransactionFilter) { f.ToBlock = 1<<64 - 2 }, whole},
		"sent":               {func(f *port.TransactionFilter) { f.TxType = port.TxTypeSent }, narrowed},
		"received":           {func(f *port.TransactionFilter) { f.TxType = port.TxTypeReceived }, narrowed},
		"from block":         {func(f *port.TransactionFilter) { f.FromBlock = 1 }, narrowed},
		"to block":           {func(f *port.TransactionFilter) { f.ToBlock = 100 }, narrowed},
		"successful":         {func(f *port.TransactionFilter) { f.SuccessOnly = true }, success},
		"sent with a value": {func(f *port.TransactionFilter) {
			f.TxType, f.MinValue = port.TxTypeSent, big.NewInt(0)
		}, narrowed},
	} {
		t.Run(name, func(t *testing.T) {
			filter := port.DefaultTransactionFilter()
			c.set(filter)
			recorder.take()
			_, _, err := s.GetTransactionsByAddressFiltered(ctx, addr, filter, port.FirstPage(10))
			require.NoError(t, err)
			sent := recorder.take()
			var kinds []string
			for _, sql := range sent {
				kinds = append(kinds, statementKind(sql))
			}
			assert.Equal(t, c.want, kinds)
			if name == "sent" {
				require.Greater(t, len(sent), 2)
				assert.Equal(t, sentStatement, sent[2])
			}
		})
	}
}
