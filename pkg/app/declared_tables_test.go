package app

import (
	"context"
	"math/big"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// typedSpec is the features.records section with declared tables version 2.
type typedSpec struct {
	declared.Spec    `yaml:",inline"`
	V2               bool     `yaml:"v2"`
	Rebuild          []string `yaml:"rebuild,omitempty"`
	MaxValueBytes    int      `yaml:"max_value_bytes,omitempty"`
	MaxArrayElements int      `yaml:"max_array_elements,omitempty"`
}

func withTyped(spec typedSpec) func(*config.Config) {
	return func(c *config.Config) {
		spec.V2 = true
		if err := c.SetFeatureSettings(records.Name, spec); err != nil {
			panic(err)
		}
	}
}

// typedReceipts declares tables of the receipts scenario as version 2.
func typedReceipts(sc *testchain.ReceiptsScenario, tables ...declared.Table) func(*config.Config) {
	spec := receiptsSpec(sc)
	if len(tables) > 0 {
		spec.Tables = tables
	}
	return withTyped(typedSpec{Spec: spec})
}

func typedOnly(t *testing.T) {
	t.Helper()
	if !testOnPostgres() {
		t.Skip("declared tables version 2 need PostgreSQL")
	}
}

// typedRows returns every row of the query over the test database of dir,
// whose schema is the search path, each row as its values joined by "|".
func typedRows(t *testing.T, dir, sql string) []string {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testPostgresDSN(t))
	require.NoError(t, err)
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "SET search_path = "+pgx.Identifier{testSchema(dir)}.Sanitize())
	require.NoError(t, err)
	rows, err := conn.Query(ctx, sql)
	require.NoError(t, err)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
		var s string
		err := r.Scan(&s)
		return s, err
	})
	require.NoError(t, err)
	return out
}

const receiptRows = `SELECT concat_ws('|', r.block_number, encode(r.merchant, 'hex'), encode(r.orderid, 'hex'),
	r.amount, r.nonce, b.number, t.hash IS NOT NULL)
	FROM declared_receipts r JOIN blocks b ON b.number = r.block_number
	LEFT JOIN transactions t ON t.hash = r.tx_hash ORDER BY r.block_number, r.log_index`

// wantReceipts is receiptRows of the scenario's payments.
func wantReceipts(sc *testchain.ReceiptsScenario) []string {
	var out []string
	for _, p := range sc.Payments {
		out = append(out, strings.Join([]string{strconv.FormatUint(p.Block, 10), common.Bytes2Hex(p.Merchant.Bytes()),
			common.Bytes2Hex(p.OrderID.Bytes()), strconv.FormatInt(p.Amount, 10), strconv.FormatInt(p.Nonce, 10),
			strconv.FormatUint(p.Block, 10), "t"}, "|"))
	}
	return out
}

// payOn appends a block with one settlement payment to the chain and to the
// scenario.
func payOn(sc *testchain.ReceiptsScenario, amount int64) {
	m := sc.Merchants[1]
	order := common.BigToHash(big.NewInt(9000 + amount))
	gp := big.NewInt(1_000_000_000)
	sc.Chain.AddBlockWithExtra([]byte("pay"), testchain.TxSpec{From: sc.Accounts[0],
		Tx: &types.LegacyTx{To: &sc.Settlement, Gas: 200000, GasPrice: gp}, GasUsed: 90000,
		Logs: []*types.Log{{Address: sc.Settlement,
			Topics: []common.Hash{testchain.SigPaymentSettled, common.BytesToHash(m.Bytes()), order, common.BytesToHash(sc.Device.Bytes())},
			Data:   append(common.LeftPadBytes(big.NewInt(amount).Bytes(), 32), common.LeftPadBytes(big.NewInt(amount+1).Bytes(), 32)...)}}})
	sc.Payments = append(sc.Payments, testchain.Payment{Block: sc.Chain.Head(), Merchant: m, OrderID: order, Device: sc.Device,
		Amount: amount, Nonce: amount + 1})
}

// forkPayments replaces the blocks above keep with one payment per amount.
func forkPayments(sc *testchain.ReceiptsScenario, keep uint64, amounts ...int64) {
	sc.Chain.Reorg(keep)
	for len(sc.Payments) > 0 && sc.Payments[len(sc.Payments)-1].Block > keep {
		sc.Payments = sc.Payments[:len(sc.Payments)-1]
	}
	for _, a := range amounts {
		payOn(sc, a)
	}
}

// TestDeclaredTablesIndexAndReorg: a version 2 table holds one typed row per
// declared log, joins with the core tables, and follows a reorganization of
// several blocks.
func TestDeclaredTablesIndexAndReorg(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	app := startRecordsApp(t, srv, dir, sc, typedReceipts(sc))
	defer app.Shutdown()
	ctx := context.Background()
	runLiveUntil(t, app, sc.Chain.Head())
	assert.Equal(t, wantReceipts(sc), typedRows(t, dir, receiptRows))
	v1, _, err := app.storage.(port.RecordReader).ListRecords(ctx, "receipts", port.FirstPage(10))
	require.NoError(t, err)
	assert.Empty(t, v1, "a version 2 table writes no version 1 record")

	forkPayments(sc, 2, 11, 12, 13, 14, 15) // blocks 3..6 are replaced by 3..7
	runLiveUntil(t, app, sc.Chain.Head())
	assert.Equal(t, wantReceipts(sc), typedRows(t, dir, receiptRows))
}

// TestDeclaredTablesDeclaredMode: the declared modes write the same rows.
func TestDeclaredTablesDeclaredMode(t *testing.T) {
	typedOnly(t)
	for name, mode := range map[string]func(*config.Config){"per block": declaredMode, "ranges": sparseMode} {
		sc := testchain.BuildReceipts()
		srv := testchain.NewServer(sc.Chain)
		dir := filepath.Join(t.TempDir(), "db")
		app := startRecordsApp(t, srv, dir, sc, mode, typedReceipts(sc))
		runLiveUntil(t, app, sc.Chain.Head())
		assert.Equal(t, []string{strconv.Itoa(len(sc.Payments))}, typedRows(t, dir, "SELECT count(*)::text FROM declared_receipts"), name)
		app.Shutdown()
		srv.Close()
	}
}

// TestDeclaredTablesEnabledLate: records switched from version 1, or a table
// added, on an indexed database is filled from the stored blocks; the
// version 1 records stay.
func TestDeclaredTablesEnabledLate(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	ctx := context.Background()
	app := startRecordsApp(t, srv, dir, sc)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()

	for range 2 { // the second start changes nothing
		app = startRecordsApp(t, srv, dir, sc, typedReceipts(sc, receiptsTable, byDeviceTable))
		app.fetcher.WaitBackground()
		assert.Equal(t, wantReceipts(sc), typedRows(t, dir, receiptRows))
		assert.Equal(t, []string{strconv.Itoa(len(sc.Payments))}, typedRows(t, dir, "SELECT count(*)::text FROM declared_by_device"))
		requireReceipts(t, ctx, app.storage.(port.RecordReader), sc) // the version 1 rows are untouched
		app.Shutdown()
	}

}

// TestDeclaredTablesRemovedAndAddedAgain: a table taken out of the
// configuration keeps its rows, still loses the rows of rolled back blocks,
// and catches up when it returns.
func TestDeclaredTablesRemovedAndAddedAgain(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	both := typedReceipts(sc, receiptsTable, byDeviceTable)
	app := startRecordsApp(t, srv, dir, sc, both)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()

	app = startRecordsApp(t, srv, dir, sc, typedReceipts(sc, byDeviceTable))
	forkPayments(sc, 2, 21, 22, 23, 24, 25)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()
	assert.Equal(t, []string{"0"}, typedRows(t, dir, "SELECT count(*)::text FROM declared_receipts WHERE block_number > 2"),
		"the rows of rolled back blocks are gone, the new blocks' are not written")

	app = startRecordsApp(t, srv, dir, sc, both)
	defer app.Shutdown()
	app.fetcher.WaitBackground()
	assert.Equal(t, wantReceipts(sc), typedRows(t, dir, receiptRows))
}

// TestDeclaredTablesTwoStarts: two processes opening a new database at once
// create each table once.
func TestDeclaredTablesTwoStarts(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	apps := make(chan *App, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			app, err := newRecordsApp(t, srv, dir, sc, typedReceipts(sc))
			apps <- app
			errs <- err
		}()
	}
	for range 2 {
		app, err := <-apps, <-errs
		require.NoError(t, err)
		defer app.Shutdown()
	}
	assert.Equal(t, []string{"declared_receipts|1"}, typedRows(t, dir,
		"SELECT namespace || '|' || version FROM schema_extension_migrations"))
}

// TestDeclaredTablesAPIRole: an API process refuses a database without the
// table it is configured with and opens it once an ingest process made it.
func TestDeclaredTablesAPIRole(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	api := func(c *config.Config) {
		c.Node.Role = config.RoleAPI
		c.API.Enabled, c.API.Host, c.API.Port = true, "127.0.0.1", freeAPIPort(t)
	}
	app := startRecordsApp(t, srv, dir, sc) // a database without declared tables
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()

	_, err := newRecordsApp(t, srv, dir, sc, typedReceipts(sc), api)
	require.ErrorContains(t, err, "start an ingest process to migrate")
	assert.Empty(t, typedRows(t, dir, "SELECT namespace FROM schema_extension_migrations"))

	app = startRecordsApp(t, srv, dir, sc, typedReceipts(sc))
	app.fetcher.WaitBackground()
	app.Shutdown()
	app = startRecordsApp(t, srv, dir, sc, typedReceipts(sc), api)
	app.Shutdown()
}

// TestDeclaredTablesLimits: a row with a value the table cannot hold, or one
// past the limits, is skipped and counted; indexing goes on.
func TestDeclaredTablesLimits(t *testing.T) {
	typedOnly(t)
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	const signature = "Noted(string text, uint8[] small, string[] words)"
	spec := receiptsSpec(sc)
	spec.Sources = []declared.Source{{Name: "settlement", Address: sc.Settlement.Hex(), Events: []string{signature}}}
	spec.Tables = []declared.Table{{Name: "notes", Source: "settlement", Event: "Noted"}}

	str, err := abi.NewType("string", "", nil)
	require.NoError(t, err)
	small, err := abi.NewType("uint8[]", "", nil)
	require.NoError(t, err)
	words, err := abi.NewType("string[]", "", nil)
	require.NoError(t, err)
	args := abi.Arguments{{Type: str}, {Type: small}, {Type: words}}
	topic := crypto.Keccak256Hash([]byte("Noted(string,uint8[],string[])"))
	gp := big.NewInt(1_000_000_000)
	note := func(text string, nums []uint8, list []string) {
		data, err := args.Pack(text, nums, list)
		require.NoError(t, err)
		sc.Chain.AddBlock(testchain.TxSpec{From: sc.Accounts[0], Tx: &types.LegacyTx{To: &sc.Settlement, Gas: 2_000_000, GasPrice: gp},
			GasUsed: 90000, Logs: []*types.Log{{Address: sc.Settlement, Topics: []common.Hash{topic}, Data: data}}})
	}
	note("kept", []uint8{1, 255}, []string{"a", "b"})
	note("nul\x00", nil, nil)
	note("ok", nil, []string{"nul\x00"})
	note("bad\xff", nil, nil)
	note("ok", nil, []string{"bad\xff"})
	note(strings.Repeat("x", 101), nil, nil)
	note("ok", nil, []string{strings.Repeat("x", 101)})
	note("ok", []uint8{1, 2, 3}, []string{"a", "b"}) // five elements
	note(strings.Repeat("y", 100), nil, []string{"a", "b", "c", "d"})

	app := startRecordsApp(t, srv, dir, sc, withTyped(typedSpec{Spec: spec, MaxValueBytes: 100, MaxArrayElements: 4}))
	defer app.Shutdown()
	runLiveUntil(t, app, sc.Chain.Head())
	assert.Equal(t, []string{
		`kept|["1", "255"]|["a", "b"]`,
		strings.Repeat("y", 100) + `|[]|["a", "b", "c", "d"]`,
	}, typedRows(t, dir, "SELECT concat_ws('|', text, small, words) FROM declared_notes ORDER BY block_number"))
}

// TestDeclaredTablesNotInExecutionMode: the configuration is refused.
func TestDeclaredTablesNotInExecutionMode(t *testing.T) {
	sc := testchain.BuildReceipts()
	cfg := config.NewConfig()
	cfg.Database.Driver = config.DriverPostgres
	cfg.Source.Execution = &config.ExecutionSourceConfig{}
	on := true
	cfg.Features = map[string]config.FeatureConfig{records.Name: {Enabled: &on}}
	typedReceipts(sc)(cfg)
	require.ErrorContains(t, validateConfig(cfg), "do not run with source.execution")
}

// TestDeclaredTablesRefused: version 2 is refused at start without
// PostgreSQL, in execution mode and for a table it cannot create.
func TestDeclaredTablesRefused(t *testing.T) {
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	long := receiptsTable
	long.Name = strings.Repeat("a", 43)
	cases := map[string]struct {
		configure []func(*config.Config)
		want      string
	}{
		"limits without v2": {[]func(*config.Config){func(c *config.Config) {
			require.NoError(t, c.SetFeatureSettings(records.Name, typedSpec{Spec: receiptsSpec(sc), MaxValueBytes: 1}))
		}}, "need v2"},
	}
	if testOnPostgres() {
		cases["long name"] = struct {
			configure []func(*config.Config)
			want      string
		}{[]func(*config.Config){typedReceipts(sc, long)}, "at most 42 bytes"}
	} else {
		cases["pebble"] = struct {
			configure []func(*config.Config)
			want      string
		}{[]func(*config.Config){typedReceipts(sc)}, "declared tables v2 need the PostgreSQL driver"}
	}
	for name, c := range cases {
		_, err := newRecordsApp(t, srv, filepath.Join(t.TempDir(), "db"), sc, c.configure...)
		assert.ErrorContains(t, err, c.want, name)
	}
}
