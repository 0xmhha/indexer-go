package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// gainingSpec is the receipts table of the given contracts and, when fixed,
// by_device of a source of its own that stays on the settlement contract.
func gainingSpec(sc *testchain.ReceiptsScenario, fixed bool, contracts ...string) declared.Spec {
	spec := receiptsSpec(sc)
	spec.Sources[0].Address, spec.Sources[0].Addresses = "", contracts
	if fixed {
		spec.Sources = append(spec.Sources, declared.Source{Name: "fixed", Address: sc.Settlement.Hex(),
			Events: []string{testchain.PaymentSettledSignature}})
		table := byDeviceTable
		table.Source = "fixed"
		spec.Tables = append(spec.Tables, table)
	}
	return spec
}

// writtenRows is every row of a declared table with the transaction that
// wrote it, which changes when the row is written again.
func writtenRows(t *testing.T, dir, table string) []string {
	t.Helper()
	return typedRows(t, dir, "SELECT concat_ws('|', xmin::text, block_number, log_index, encode(address, 'hex')) FROM "+
		table+" ORDER BY block_number, log_index")
}

// TestDeclaredTablesGainContract: a version 2 table whose source gains a
// contract is filled again from the start without being dropped: it gets the
// contract's earlier logs, its rows stay as they were written, and a table
// that did not change is not processed again (a row removed from it by hand
// stays removed).
func TestDeclaredTablesGainContract(t *testing.T) {
	typedOnly(t)
	for name, fixed := range map[string]bool{"alone": false, "with an unchanged table": true} {
		t.Run(name, func(t *testing.T) {
			sc := testchain.BuildReceipts()
			srv := testchain.NewServer(sc.Chain)
			defer srv.Close()
			dir := filepath.Join(t.TempDir(), "db")
			app := startRecordsApp(t, srv, dir, sc, withTyped(typedSpec{Spec: gainingSpec(sc, fixed, sc.Settlement.Hex())}))
			runLiveUntil(t, app, sc.Chain.Head())
			app.Shutdown()
			before := writtenRows(t, dir, "declared_receipts")
			require.Len(t, before, len(sc.Payments))
			var unchanged []string
			if fixed {
				// A backfill of by_device would store this row again.
				typedRows(t, dir, `DELETE FROM declared_by_device WHERE (block_number, log_index) =
					(SELECT block_number, log_index FROM declared_by_device ORDER BY block_number, log_index LIMIT 1) RETURNING ''`)
				unchanged = writtenRows(t, dir, "declared_by_device")
				require.Len(t, unchanged, len(sc.Payments)-1)
			}

			app = startRecordsApp(t, srv, dir, sc,
				withTyped(typedSpec{Spec: gainingSpec(sc, fixed, sc.Settlement.Hex(), sc.Other.Hex())}))
			defer app.Shutdown()
			app.fetcher.WaitBackground()
			after := writtenRows(t, dir, "declared_receipts")
			assert.Len(t, after, len(before)+1, "the added contract's earlier log is a row now")
			assert.Subset(t, after, before, "the existing rows are not written again")
			assert.Equal(t, []string{"1"}, typedRows(t, dir, "SELECT count(*)::text FROM declared_receipts WHERE address = decode('"+
				strings.ToLower(sc.Other.Hex()[2:])+"', 'hex')"))
			if fixed {
				assert.Equal(t, unchanged, writtenRows(t, dir, "declared_by_device"))
			}
		})
	}
}

// rangeFailer stands between an app and srv and, while failing, refuses the
// log requests that begin at block LogRange or above. It records where each
// log request began.
type rangeFailer struct {
	*httptest.Server
	failing atomic.Bool
	mu      sync.Mutex
	from    []uint64
}

func newRangeFailer(t *testing.T, srv *testchain.Server) *rangeFailer {
	t.Helper()
	f := &rangeFailer{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		type call struct {
			ID     json.RawMessage   `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		var calls []call
		if json.Unmarshal(body, &calls) != nil {
			calls = make([]call, 1)
			_ = json.Unmarshal(body, &calls[0])
		}
		for _, c := range calls {
			if c.Method != "eth_getLogs" || len(c.Params) == 0 {
				continue
			}
			var filter struct {
				FromBlock string `json:"fromBlock"`
			}
			_ = json.Unmarshal(c.Params[0], &filter)
			from, err := strconv.ParseUint(strings.TrimPrefix(filter.FromBlock, "0x"), 16, 64)
			if err != nil {
				continue
			}
			f.mu.Lock()
			f.from = append(f.from, from)
			f.mu.Unlock()
			if from >= 1000 && f.failing.Load() {
				http.Error(w, "refused by the test", http.StatusServiceUnavailable)
				return
			}
		}
		res, err := http.Post(srv.URL(), "application/json", bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer func() { _ = res.Body.Close() }()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	}))
	t.Cleanup(f.Close)
	return f
}

// starts returns where the log requests since the last call began.
func (f *rangeFailer) starts() []uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.from
	f.from = nil
	return out
}

// waitRebuilt waits until the rebuild of records/receipts has stored the
// first range and has only the blocks above it left.
func waitRebuilt(t *testing.T, app *App) {
	t.Helper()
	require.Eventually(t, func() bool {
		states, err := app.storage.(port.FeatureStateStore).FeatureStates(context.Background())
		gap := states["records/receipts"].Gap
		return err == nil && gap != nil && gap.From == 1000
	}, 30*time.Second, 10*time.Millisecond)
}

// resumableReceipts has payments on both sides of the first backfill range.
func resumableReceipts() *testchain.ReceiptsScenario {
	sc := longReceipts(1_050)
	payOn(sc, 31)
	return sc
}

// TestRecordsRebuildResumes: a rebuild stopped after its first range resumes
// after it on the next start, without removing the table's records again.
// Until then the table holds part of the records and its state names the gap.
func TestRecordsRebuildResumes(t *testing.T) {
	if testing.Short() {
		t.Skip("long: backfills a table over many blocks")
	}
	ctx := context.Background()
	sc := resumableReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	node := newRangeFailer(t, srv)
	viaNode := func(c *config.Config) { c.RPC.Endpoint = node.URL }
	dir := filepath.Join(t.TempDir(), "db")
	app := startRecordsApp(t, srv, dir, sc, sparseMode, viaNode)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()

	spec := receiptsSpec(sc)
	spec.Tables[0].Keys = [][]string{{"merchant"}}
	rebuild := withRebuild(spec, "receipts")
	list := func(app *App) []*port.Record {
		got, _, err := app.storage.(port.RecordReader).ListRecords(ctx, "receipts", port.FirstPage(100))
		require.NoError(t, err)
		return got
	}
	node.failing.Store(true)
	node.starts()
	app = startRecordsApp(t, srv, dir, sc, sparseMode, viaNode, rebuild)
	waitRebuilt(t, app)
	assert.Len(t, list(app), len(sc.Payments)-1, "the first range only")
	app.Shutdown()

	node.failing.Store(false)
	node.starts()
	app = startRecordsApp(t, srv, dir, sc, sparseMode, viaNode, rebuild)
	defer app.Shutdown()
	app.fetcher.WaitBackground()
	assert.Equal(t, []uint64{1000}, node.starts(), "the stored range is not read again")
	assert.Len(t, list(app), len(sc.Payments))
}

// TestDeclaredTablesReadDuringRebuild: between the steps of a version 2
// table's backfill an API process of the new definition reads the rows stored
// so far, with the gap in the feature state, and one of the old definition is
// told its columns do not exist. The backfill stopped here resumes without
// dropping the table.
func TestDeclaredTablesReadDuringRebuild(t *testing.T) {
	typedOnly(t)
	if testing.Short() {
		t.Skip("long: backfills a table over many blocks")
	}
	sc := resumableReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	node := newRangeFailer(t, srv)
	viaNode := func(c *config.Config) { c.RPC.Endpoint = node.URL }
	api := func(c *config.Config) {
		c.Node.Role = config.RoleAPI
		c.API.Enabled, c.API.Host, c.API.Port = true, "127.0.0.1", freeAPIPort(t)
	}
	dir := filepath.Join(t.TempDir(), "db")
	original := typedReceipts(sc)
	app := startRecordsApp(t, srv, dir, sc, sparseMode, viaNode, original)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()

	read := func(app *App) ([]*port.DeclaredRow, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		rows, _, err := app.storage.(port.DeclaredTableStore).ListDeclaredRows(ctx, port.DeclaredQuery{Table: "receipts", Limit: 100})
		return rows, err
	}
	old := startRecordsApp(t, srv, dir, sc, sparseMode, original, api)
	defer old.Shutdown()
	rows, err := read(old)
	require.NoError(t, err)
	require.Len(t, rows, len(sc.Payments))

	rebuild := withTyped(typedSpec{Spec: renamedReceipts(sc), Rebuild: []string{"receipts"}})
	node.failing.Store(true)
	app = startRecordsApp(t, srv, dir, sc, sparseMode, viaNode, rebuild)
	waitRebuilt(t, app)
	_, err = read(old)
	assert.ErrorContains(t, err, "does not exist", "the columns it asks for are gone")
	reader := startRecordsApp(t, srv, dir, sc, sparseMode, rebuild, api)
	rows, err = read(reader)
	require.NoError(t, err)
	assert.Len(t, rows, len(sc.Payments)-1, "the first range only")
	states, err := reader.storage.(port.FeatureStateStore).FeatureStates(context.Background())
	require.NoError(t, err)
	assert.NotNil(t, states["records/receipts"].Gap, "the answer is not complete")
	reader.Shutdown()
	app.Shutdown()
	first := writtenRows(t, dir, "declared_receipts")

	node.failing.Store(false)
	app = startRecordsApp(t, srv, dir, sc, sparseMode, viaNode, rebuild)
	defer app.Shutdown()
	app.fetcher.WaitBackground()
	after := writtenRows(t, dir, "declared_receipts")
	assert.Len(t, after, len(sc.Payments))
	assert.Subset(t, after, first, "the table is not dropped again")
}

// TestDeclaredTablesRebuildWaitsForReaders: a rebuild gives up on a table a
// transaction keeps reading, leaving the old table, instead of holding later
// readers behind its lock.
func TestDeclaredTablesRebuildWaitsForReaders(t *testing.T) {
	typedOnly(t)
	ctx := context.Background()
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	app := startRecordsApp(t, srv, dir, sc, typedReceipts(sc))
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()
	before := writtenRows(t, dir, "declared_receipts")

	conn, err := pgx.Connect(ctx, testPostgresDSN(t))
	require.NoError(t, err)
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	require.NoError(t, err)
	var n int
	require.NoError(t, tx.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{testSchema(dir), "declared_receipts"}.Sanitize()).Scan(&n))

	rebuild := withTyped(typedSpec{Spec: renamedReceipts(sc), Rebuild: []string{"receipts"}})
	start := time.Now()
	_, err = newRecordsApp(t, srv, dir, sc, rebuild)
	require.ErrorContains(t, err, "lock timeout")
	assert.Less(t, time.Since(start), 30*time.Second)
	require.NoError(t, tx.Rollback(ctx))
	assert.Equal(t, before, writtenRows(t, dir, "declared_receipts"))

	app = startRecordsApp(t, srv, dir, sc, rebuild)
	app.Shutdown()
}

// TestRecordsServedByAPIRole: an API process serves the declared tables of
// its own configuration, and none with the feature off.
func TestRecordsServedByAPIRole(t *testing.T) {
	if !testOnPostgres() {
		t.Skip("node.role api needs PostgreSQL")
	}
	sc := testchain.BuildReceipts()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	dir := filepath.Join(t.TempDir(), "db")
	app := startRecordsApp(t, srv, dir, sc)
	runLiveUntil(t, app, sc.Chain.Head())
	app.Shutdown()

	const query = `{"query":"{ records(table: \"receipts\") { nodes { blockNumber } } }"}`
	for name, on := range map[string]bool{"on": true, "off": false} {
		app = startRecordsApp(t, srv, dir, sc, func(c *config.Config) {
			c.Node.Role = config.RoleAPI
			c.API.Enabled, c.API.EnableGraphQL, c.API.Host, c.API.Port = true, true, "127.0.0.1", freeAPIPort(t)
			c.Features[records.Name] = config.FeatureConfig{Enabled: &on}
			if on {
				require.NoError(t, c.SetFeatureSettings(records.Name, receiptsSpec(sc)))
				fc := c.Features[records.Name]
				fc.Enabled = &on
				c.Features[records.Name] = fc
			}
		})
		body := serve(t, app.apiServer.Router(), http.MethodPost, "/graphql", query)
		if on {
			assert.Contains(t, body, "blockNumber", name)
			assert.NotContains(t, body, "errors", name)
		} else {
			assert.Contains(t, body, "no declared tables are served (features.records)", name)
		}
		app.Shutdown()
	}
}
