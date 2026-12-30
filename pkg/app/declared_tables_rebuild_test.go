package app

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/query"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// renamedReceipts declares the same event under other argument names: a table
// of other columns.
func renamedReceipts(sc *testchain.ReceiptsScenario) declared.Spec {
	spec := receiptsSpec(sc)
	spec.Sources[0].Events = []string{"PaymentSettled(address indexed shop, bytes32 indexed orderId, address indexed device, uint256 total, uint256 nonce)"}
	spec.Tables = []declared.Table{{Name: "receipts", Source: "settlement", Event: "PaymentSettled"}}
	return spec
}

// TestDeclaredTablesRebuilt: a table whose columns change stops startup
// unless it may be rebuilt; a crash before the rebuild commits leaves the old
// table, its ledger row and its state; the next start rebuilds it.
func TestDeclaredTablesRebuilt(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	ctx := context.Background()
	app := startRecordsApp(t, srv, dir, sc, typedReceipts(sc))
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()

	spec := renamedReceipts(sc)
	spec.Tables[0].Keys = [][]string{{"shop", "orderId"}}
	const state = `SELECT concat_ws('|', (SELECT encode(checksum, 'hex') FROM schema_extension_migrations WHERE namespace = 'declared_receipts'),
		(SELECT string_agg(column_name, ',' ORDER BY ordinal_position) FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'declared_receipts'),
		(SELECT count(*) FROM declared_receipts),
		(SELECT encode(value, 'hex') FROM kv WHERE convert_from(key, 'UTF8') = '/meta/features/records/receipts'))`
	old := typedRows(t, dir, state)

	_, err := newRecordsApp(t, srv, dir, sc, withTyped(typedSpec{Spec: spec}))
	require.ErrorContains(t, err, "declared_receipts migration 1 differs")
	assert.Equal(t, old, typedRows(t, dir, state))

	rebuild := withTyped(typedSpec{Spec: spec, Rebuild: []string{"receipts"}})
	crash := errors.New("crash before the reset commits")
	resetCommitHook = func() error { return crash }
	_, err = newRecordsApp(t, srv, dir, sc, rebuild)
	resetCommitHook = nil
	require.ErrorIs(t, err, crash)
	assert.Equal(t, old, typedRows(t, dir, state), "nothing of the rebuild is left")

	app = startRecordsApp(t, srv, dir, sc, rebuild)
	app.fetcher.WaitBackground()
	assert.Equal(t, wantReceipts(sc), typedRows(t, dir, `SELECT concat_ws('|', r.block_number, encode(r.shop, 'hex'),
		encode(r.orderid, 'hex'), r.total, r.nonce, b.number, t.hash IS NOT NULL)
		FROM declared_receipts r JOIN blocks b ON b.number = r.block_number
		LEFT JOIN transactions t ON t.hash = r.tx_hash ORDER BY r.block_number, r.log_index`))
	payOn(sc, 31)
	runLiveUntil(t, app, sc.Chain.Head())
	forkPayments(sc, sc.Chain.Head()-1, 32, 33)
	runLiveUntil(t, app, sc.Chain.Head())
	assert.Equal(t, []string{strconv.Itoa(len(sc.Payments))}, typedRows(t, dir, "SELECT count(*)::text FROM declared_receipts"),
		"the rebuilt table follows reorganizations")
	app.Shutdown()

	app = startRecordsApp(t, srv, dir, sc, rebuild)
	defer app.Shutdown()
	rows, _, err := app.storage.(port.DeclaredTableStore).ListDeclaredRows(ctx, port.DeclaredQuery{Table: "receipts", Limit: 100})
	require.NoError(t, err)
	assert.Len(t, rows, len(sc.Payments), "still listed but unchanged: kept")
}

// TestDeclaredTablesFromVersion1AndBack: version 2 after version 1 holds only
// what its own definition indexes, even over a table left by an earlier
// version 2 run.
func TestDeclaredTablesFromVersion1AndBack(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	spec := receiptsSpec(sc)
	spec.Sources[0].Address = ""
	spec.Sources[0].Addresses = []string{sc.Settlement.Hex(), sc.Other.Hex()}
	const count = "SELECT count(*)::text FROM declared_receipts"
	app := startRecordsApp(t, srv, dir, sc, withTyped(typedSpec{Spec: spec}))
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()
	assert.Equal(t, []string{strconv.Itoa(len(sc.Payments) + 1)}, typedRows(t, dir, count), "both contracts")

	_, err := newRecordsApp(t, srv, dir, sc)
	require.ErrorContains(t, err, "records/receipts changed since it was indexed", "back to version 1 needs a rebuild")
	app = startRecordsApp(t, srv, dir, sc, withRebuild(receiptsSpec(sc), "receipts"))
	app.fetcher.WaitBackground()
	requireReceipts(t, context.Background(), app.storage.(port.RecordReader), sc)
	app.Shutdown()

	app = startRecordsApp(t, srv, dir, sc, typedReceipts(sc))
	defer app.Shutdown()
	app.fetcher.WaitBackground()
	assert.Equal(t, wantReceipts(sc), typedRows(t, dir, receiptRows), "the other contract's row is gone")
}

// TestDeclaredTablesReindex: a reindex lets a changed table be created anew,
// and a table filled again after it is kept from the next change.
func TestDeclaredTablesReindex(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	var app *App
	app = startRecordsApp(t, srv, dir, sc, typedReceipts(sc))
	runLiveUntil(t, app, sc.Chain.Head())
	cfg := app.config
	app.Shutdown()

	renamed := withTyped(typedSpec{Spec: renamedReceipts(sc)})
	const count = "SELECT count(*)::text FROM declared_receipts"
	want := []string{strconv.Itoa(len(sc.Payments))}
	require.NoError(t, reindexDatabases(cfg, app.logger))
	app = startRecordsApp(t, srv, dir, sc, renamed)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()
	assert.Equal(t, want, typedRows(t, dir, count+" WHERE shop IS NOT NULL"))

	// The definition stays, and the next one is not allowed a rebuild.
	require.NoError(t, reindexDatabases(cfg, app.logger))
	app = startRecordsApp(t, srv, dir, sc, renamed)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()
	_, err := newRecordsApp(t, srv, dir, sc, typedReceipts(sc))
	require.ErrorContains(t, err, "declared_receipts migration 1 differs")
	assert.Equal(t, want, typedRows(t, dir, count), "the rows are kept")
	app = startRecordsApp(t, srv, dir, sc, renamed)
	app.Shutdown()
}

// TestDeclaredTablesChangedBeforeTheFirstBlock: a definition changed while
// nothing is indexed needs no rebuild and does not stop ingest.
func TestDeclaredTablesChangedBeforeTheFirstBlock(t *testing.T) {
	typedOnly(t)
	for name, rebuild := range map[string][]string{"plain": nil, "rebuild": {"receipts"}} {
		t.Run(name, func(t *testing.T) {
			sc := testchain.BuildReceipts()
			srv := testchain.NewServer(sc.Chain)
			defer srv.Close()
			dir := filepath.Join(t.TempDir(), "db")
			startRecordsApp(t, srv, dir, sc, typedReceipts(sc)).Shutdown()
			app := startRecordsApp(t, srv, dir, sc, withTyped(typedSpec{Spec: renamedReceipts(sc), Rebuild: rebuild}))
			defer app.Shutdown()
			runLiveUntil(t, app, sc.Chain.Head())
			assert.Equal(t, []string{strconv.Itoa(len(sc.Payments))}, typedRows(t, dir,
				"SELECT count(*)::text FROM declared_receipts WHERE shop IS NOT NULL"))
		})
	}
}

// TestDeclaredTablesLookupRefused: version 2 rows are not served as version 1
// records, which would answer an empty list.
func TestDeclaredTablesLookupRefused(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	app := startRecordsApp(t, srv, filepath.Join(t.TempDir(), "db"), sc, typedReceipts(sc))
	defer app.Shutdown()
	ctx := context.Background()
	runLiveUntil(t, app, sc.Chain.Head())
	_, _, err := records.LookupRecords(ctx, app.storage, "receipts",
		map[string]string{"merchant": sc.Merchants[0].Hex(), "orderId": sc.Payments[0].OrderID.Hex()}, port.FirstPage(10))
	require.ErrorIs(t, err, records.ErrTypedNotServed)
	h, err := graphql.NewHandler(app.storage, zap.NewNop())
	require.NoError(t, err)
	res := h.ExecuteQuery(`{ records(table: "receipts") { nodes { blockNumber } } }`, nil)
	require.Len(t, res.Errors, 1)
	assert.Contains(t, res.Errors[0].Message, "not served as records")

	store := app.storage.(port.DeclaredTableStore)
	q := port.DeclaredQuery{Table: "receipts", OrderBy: []string{"amount"}, Descending: true, Limit: 2,
		Filters: []port.DeclaredFilter{{Column: "amount", Op: query.OpAtLeast, Values: []query.Value{query.Int(1000)}}}}
	var amounts []string
	for {
		rows, next, err := store.ListDeclaredRows(ctx, q)
		require.NoError(t, err)
		for _, r := range rows {
			amounts = append(amounts, r.Fields[3].Value.Numeric.String())
		}
		if next == "" {
			break
		}
		q.After = next
	}
	assert.Equal(t, []string{"2500", "2500", "1200"}, amounts, "a range, ordered, over two pages")
}
