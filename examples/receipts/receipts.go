// Package receipts is an example of a project's own handlers built on the
// indexer's extension points (feature, storage keyspace, HTTP routes,
// declared records) without changing the indexer: the receipt lookup of
// a payment settlement contract (the P07 receipt indexer).
//
// It reproduces the P07 receipt indexer on the indexer framework
// (refactoring plan R6-3; acceptance_test.go checks P07-FR-01 to 06). The
// indexer stores the contract's PaymentSettled logs as the records of a
// declared table (features.records, indexer.mode declared). This package
// adds:
//
//   - GET /receipts/{merchant}/{orderId}: the earliest PaymentSettled log
//     of the order, marked duplicate when the order settled more than once;
//     404 NOT_INDEXED, or 503 RPC_STALE while indexing is more than
//     StaleBlocks behind the finalized head;
//   - GET /healthz: the indexed block (cursor), the lag and whether the
//     live loop has polled;
//   - the receipts.totals feature, which keeps each merchant's receipt
//     count and amount in the indexer's key-value store, block by block,
//     and GET /merchants/{merchant}/totals.
package receipts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// Table is the declared table of PaymentSettled logs. It must be a version 1
// table (features.records.v2 off) with the key [merchant, orderId], in either
// order: the receipt lookup reads that key.
const Table = "receipts"

// TotalsName is the feature keeping each merchant's totals.
const TotalsName = "receipts.totals"

const totalsPrefix = "/x/receipts/total/"

// StaleBlocks: a missing receipt is 503 RPC_STALE instead of 404 while
// indexing is more than this many blocks behind (P07 design 4).
const StaleBlocks = 60

func init() {
	feature.Register(totals{})
	storage.RegisterKeyspace(TotalsName, storage.ChainData, "/x/receipts/")
	api.RegisterRoute(api.Route{Method: http.MethodGet, Pattern: "/receipts/{merchant}/{orderId}", Handler: receiptRoute})
	api.RegisterRoute(api.Route{Method: http.MethodGet, Pattern: "/healthz", Handler: healthRoute})
	api.RegisterRoute(api.Route{Method: http.MethodGet, Pattern: "/merchants/{merchant}/totals", Handler: totalsRoute})
}

// Receipt is the response of GET /receipts/{merchant}/{orderId}.
type Receipt struct {
	Merchant    string `json:"merchant"`
	OrderID     string `json:"orderId"`
	Device      string `json:"device"`
	Amount      string `json:"amount"`
	BlockNumber uint64 `json:"blockNumber"`
	BlockTime   uint64 `json:"blockTime"`
	TxHashShort string `json:"txHashShort"`
	Duplicate   bool   `json:"duplicate"`
}

// Short writes a hash as 0x, its next 6 digits, "…" and its last 4.
func Short(h string) string {
	if len(h) < 12 {
		return h
	}
	return h[:8] + "…" + h[len(h)-4:]
}

var (
	addressPattern = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)
	orderPattern   = regexp.MustCompile(`^0x[0-9a-fA-F]{64}$`)
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func receiptRoute(store port.QueryStore, logger *zap.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		merchant, order := api.URLParam(r, "merchant"), api.URLParam(r, "orderId")
		if !addressPattern.MatchString(merchant) || !orderPattern.MatchString(order) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "BAD_REQUEST"})
			return
		}
		// The earliest two logs of the order: one is the receipt, two mean
		// the order settled twice.
		recs, err := receiptsOf(r.Context(), store, merchant, order)
		if err != nil {
			logger.Error("Receipt lookup failed", zap.Error(err))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
			return
		}
		if len(recs) == 0 {
			// Not indexed may also mean indexing is behind: say so.
			if p, err := fetch.IndexingOf(r.Context(), store); err == nil && p.Lag() > StaleBlocks {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "RPC_STALE", "cursor": p.Indexed})
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "NOT_INDEXED"})
			return
		}
		first := recs[0]
		writeJSON(w, http.StatusOK, Receipt{
			Merchant: checksum(first.Fields["merchant"]), OrderID: first.Fields["orderId"], Device: checksum(first.Fields["device"]),
			Amount: first.Fields["amount"], BlockNumber: first.BlockNumber, BlockTime: first.BlockTime,
			TxHashShort: Short(first.TxHash.Hex()), Duplicate: len(recs) > 1,
		})
	})
}

// receiptsOf reads the records of the table's [merchant, orderId] key; the
// patterns above have checked the values. A route is given the storage and not
// the configuration, so it takes the key from the definition the table is
// indexed under. Where it cannot read the table it answers an error: an empty
// answer would say that a settled order is not indexed.
func receiptsOf(ctx context.Context, store port.QueryStore, merchant, order string) ([]*port.Record, error) {
	reader, ok := store.(port.RecordReader)
	if !ok {
		return nil, errors.New("the storage keeps no records")
	}
	key, filling, err := receiptKey(ctx, store, normalize(merchant), normalize(order))
	if err != nil {
		return nil, err
	}
	recs, _, err := reader.ListRecordsByKey(ctx, Table, key, port.Page{Limit: 2})
	if err == nil && len(recs) == 0 && filling {
		return nil, fmt.Errorf("the table %q is still being filled", Table)
	}
	return recs, err
}

// receiptKey is the lookup key of the indexed table, in its declared order,
// and whether earlier blocks of the table are still being filled.
func receiptKey(ctx context.Context, store port.QueryStore, merchant, order string) (port.RecordKey, bool, error) {
	var none port.RecordKey
	states, ok := store.(port.FeatureStateStore)
	if !ok {
		return none, false, errors.New("the storage keeps no feature states")
	}
	all, err := states.FeatureStates(ctx)
	if err != nil {
		return none, false, err
	}
	state := all[records.Name+feature.PartSeparator+Table]
	if !state.Active {
		return none, false, fmt.Errorf("the table %q is not indexed (features.records)", Table)
	}
	var def declared.TableDefinition
	if err := json.Unmarshal([]byte(state.Definition), &def); err != nil {
		return none, false, fmt.Errorf("the definition of the table %q: %w", Table, err)
	}
	if def.Version != 0 {
		return none, false, fmt.Errorf("the table %q is not of version 1", Table)
	}
	for _, id := range def.Keys {
		switch id {
		case declared.KeyID([]string{"merchant", "orderId"}):
			return port.RecordKey{ID: id, Values: []string{merchant, order}}, state.Gap != nil, nil
		case declared.KeyID([]string{"orderId", "merchant"}):
			return port.RecordKey{ID: id, Values: []string{order, merchant}}, state.Gap != nil, nil
		}
	}
	return none, false, fmt.Errorf("the table %q declares no key [merchant, orderId]", Table)
}

// checksum writes an address with the EIP-55 checksum, as P07 answers.
func checksum(address string) string { return common.HexToAddress(address).Hex() }

func healthRoute(store port.QueryStore, logger *zap.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := fetch.IndexingOf(r.Context(), store)
		if err != nil {
			logger.Error("Progress failed", zap.Error(err))
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"cursor": p.Indexed, "lag": p.Lag(), "polled": p.Polled})
	})
}

// Totals are a merchant's receipts so far.
type Totals struct {
	Receipts uint64 `json:"receipts"`
	Amount   string `json:"amount"`
}

func totalsKey(merchant string) []byte { return []byte(totalsPrefix + merchant) }

func readTotals(ctx context.Context, kv port.KV, merchant string) (Totals, error) {
	data, err := kv.Get(ctx, totalsKey(merchant))
	if errors.Is(err, port.ErrNotFound) {
		return Totals{Amount: "0"}, nil
	}
	if err != nil {
		return Totals{}, err
	}
	var t Totals
	return t, json.Unmarshal(data, &t)
}

// totals is the receipts.totals feature.
type totals struct{}

func (totals) Name() string       { return TotalsName }
func (totals) Requires() []string { return []string{"records"} }

// Sums do not depend on the order blocks are processed in.
func (totals) OrderIndependent() bool { return true }

// It reads only the declared logs, so it runs with indexer.mode declared.
func (totals) LogsOnly() bool { return true }

func (totals) Register(r feature.Registrar) error {
	deps := r.Deps()
	tables, err := records.Settings(deps.DecodeSettings)
	if err != nil {
		return err
	}
	table, ok := tables.Table(Table)
	if !ok {
		return fmt.Errorf("%s needs the declared table %q", TotalsName, Table)
	}
	// The receipt lookup reads this table, so a start it could not serve is
	// refused.
	if _, ok := table.Key([]string{"merchant", "orderId"}); !ok || table.Typed != nil {
		return fmt.Errorf("%s needs the table %q to be of version 1 (features.records.v2 off) with the key [merchant, orderId]",
			TotalsName, Table)
	}
	kv, ok := deps.Storage.(port.KV)
	if !ok {
		return errors.New("the storage has no key-value store")
	}
	r.OnBlock(feature.BlockHandlerFunc(func(ctx context.Context, b *feature.Block) error {
		for _, receipt := range b.Receipts {
			for _, l := range receipt.Logs {
				if !matches(tables, table, l) {
					continue
				}
				fields, err := table.Decode(l)
				if err != nil {
					continue // the records feature warns about it
				}
				if err := add(ctx, kv, fields["merchant"], fields["amount"]); err != nil {
					return err
				}
			}
		}
		return nil
	}))
	return nil
}

func matches(tables *declared.Plan, table *declared.TablePlan, l *model.Log) bool {
	for _, t := range tables.Match(l) {
		if t == table {
			return true
		}
	}
	return false
}

// add adds a receipt to a merchant's totals; inside the block transaction
// a later read sees the write.
func add(ctx context.Context, kv port.KV, merchant, amount string) error {
	t, err := readTotals(ctx, kv, merchant)
	if err != nil {
		return err
	}
	sum, ok1 := new(big.Int).SetString(t.Amount, 10)
	a, ok2 := new(big.Int).SetString(amount, 10)
	if !ok1 || !ok2 {
		return fmt.Errorf("amounts %q and %q", t.Amount, amount)
	}
	t.Receipts++
	t.Amount = sum.Add(sum, a).String()
	data, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return kv.Put(ctx, totalsKey(merchant), data)
}

func totalsRoute(store port.QueryStore, logger *zap.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		merchant := api.URLParam(r, "merchant")
		if !addressPattern.MatchString(merchant) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "BAD_REQUEST"})
			return
		}
		var err error = errors.New("the storage has no key-value store")
		if kv, ok := store.(port.KV); ok {
			var t Totals
			if t, err = readTotals(r.Context(), kv, normalize(merchant)); err == nil {
				writeJSON(w, http.StatusOK, t)
				return
			}
		}
		logger.Error("Totals lookup failed", zap.Error(err))
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "INTERNAL"})
	})
}

// normalize writes an address or a hash as records store it (lower-case).
func normalize(hex string) string {
	b := []byte(hex)
	for i, c := range b {
		if c >= 'A' && c <= 'F' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
