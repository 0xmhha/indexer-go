// Package records is the records feature (refactoring plan R6-1): it
// stores the logs of the tables declared in features.records (see
// pkg/declared) as records, indexed under each declared key.
package records

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// Name is the feature name.
const Name = "records"

// Spec is the feature's section: the declaration and the tables that may
// be rebuilt.
type Spec struct {
	declared.Spec `yaml:",inline"`
	// Rebuild names tables whose records may be removed and indexed again
	// from the start when their definition changed in a way that does not
	// extend them (another event or keys, fewer contracts). Without it
	// such a change stops startup. Queries of a table see only part of it
	// until its rebuild completes.
	Rebuild []string `yaml:"rebuild"`
	// V2 stores every table as a database table with one column per event
	// argument (declared_<name>), which needs PostgreSQL.
	V2 bool `yaml:"v2"`
	// MaxValueBytes and MaxArrayElements bound a row of such a table
	// (declared.Limits); 0 is the default.
	MaxValueBytes    int `yaml:"max_value_bytes"`
	MaxArrayElements int `yaml:"max_array_elements"`
}

// Settings decodes the feature's settings and compiles them.
func Settings(decode func(feature string, into any) error) (*declared.Plan, error) {
	plan, _, err := Declaration(decode)
	return plan, err
}

// ErrNeedPostgres is why version 2 tables do not start on another storage.
var ErrNeedPostgres = errors.New("features.records: declared tables v2 need the PostgreSQL driver")

// Declaration is Settings with the names of the tables that may be rebuilt.
// With v2 every table of the plan is Typed and has a database schema
// (declared.TablePlan.Schema).
func Declaration(decode func(feature string, into any) error) (*declared.Plan, map[string]bool, error) {
	var spec Spec
	if err := decode(Name, &spec); err != nil {
		return nil, nil, err
	}
	plan, err := declared.Compile(spec.Spec)
	if err != nil {
		return nil, nil, fmt.Errorf("features.%s: %w", Name, err)
	}
	rebuild := map[string]bool{}
	for _, name := range spec.Rebuild {
		if _, ok := plan.Table(name); !ok {
			return nil, nil, fmt.Errorf("features.%s.rebuild: table %q is not declared", Name, name)
		}
		rebuild[name] = true
	}
	limits := declared.Limits{Bytes: spec.MaxValueBytes, Elements: spec.MaxArrayElements}
	switch {
	case limits.Bytes < 0 || limits.Elements < 0:
		return nil, nil, fmt.Errorf("features.%s: max_value_bytes and max_array_elements cannot be negative", Name)
	case !spec.V2 && limits != (declared.Limits{}):
		return nil, nil, fmt.Errorf("features.%s: max_value_bytes and max_array_elements need v2", Name)
	case !spec.V2:
		return plan, rebuild, nil
	}
	if limits.Bytes == 0 {
		limits.Bytes = declared.DefaultMaxBytes
	}
	if limits.Elements == 0 {
		limits.Elements = declared.DefaultMaxElements
	}
	for _, t := range plan.Tables {
		if _, err := t.Schema(); err != nil {
			return nil, nil, fmt.Errorf("features.%s: %w", Name, err)
		}
		t.Typed = &limits
	}
	return plan, rebuild, nil
}

type recordsFeature struct{}

func (recordsFeature) Name() string       { return Name }
func (recordsFeature) Requires() []string { return nil }

// records is order-independent: a record is identified by its log.
func (recordsFeature) OrderIndependent() bool { return true }

// EvolvePart implements feature.PartEvolver: a table that gained contracts
// (same event and keys) is backfilled again from the start, which stores
// the added contracts' logs and rewrites the existing records unchanged; any
// other change needs a new table name or a reindex.
func (recordsFeature) EvolvePart(part, stored, current string) feature.PartChange {
	var cur declared.TableDefinition
	if err := json.Unmarshal([]byte(current), &cur); err != nil {
		return feature.PartIncompatible
	}
	switch declared.CompareDefinitions(stored, cur) {
	case declared.DefinitionUnchanged:
		return feature.PartUnchanged
	case declared.DefinitionExtended:
		return feature.PartExtended
	case declared.DefinitionReplaced:
		return feature.PartReplaced
	}
	return feature.PartIncompatible
}

// LogsOnly marks the feature as reading only the logs of the declared
// contracts, so it runs in the declared ingest mode.
func (recordsFeature) LogsOnly() bool { return true }

func (recordsFeature) Register(r feature.Registrar) error {
	deps := r.Deps()
	store, ok := deps.Storage.(port.RecordWriter)
	if !ok {
		return errors.New("storage does not support records")
	}
	plan, rebuild, err := Declaration(deps.DecodeSettings)
	if err != nil {
		return err
	}
	typed := len(plan.Tables) > 0 && plan.Tables[0].Typed != nil
	typedStore, ok := deps.Storage.(port.DeclaredTableStore)
	if typed && !ok {
		return ErrNeedPostgres
	}
	logger := deps.Logger
	if logger == nil {
		logger = zap.NewNop()
	}
	// Each table is a part, so a table added to an indexed database is
	// backfilled alone and a table whose definition changed is refused
	// unless it may be rebuilt.
	if pr, ok := r.(feature.PartRegistrar); ok {
		for _, t := range plan.Tables {
			h := &handler{store: store, plan: plan, table: t, rebuild: rebuild[t.Name], logger: logger}
			if typed {
				schema, err := t.Schema()
				if err != nil {
					return err
				}
				h.typed, h.schema, h.warned = typedStore, schema, &sync.Map{}
			}
			pr.OnPart(t.Name, t.Definition(), h)
		}
		return nil
	}
	if typed {
		return errors.New("records: declared tables v2 need a registry with parts")
	}
	r.OnBlock(&handler{store: store, plan: plan, logger: logger})
	return nil
}

func init() { feature.Register(recordsFeature{}) }

type handler struct {
	store port.RecordWriter
	plan  *declared.Plan
	// table, when set, is the one table the handler stores; every table
	// otherwise.
	table *declared.TablePlan
	// rebuild: the table is listed in features.records.rebuild.
	rebuild bool
	logger  *zap.Logger
	// typed, when set, stores table as a version 2 table of schema; warned
	// holds the refusals already logged.
	typed  port.DeclaredTableStore
	schema *declared.TableSchema
	warned *sync.Map
}

// RebuildAllowed implements feature.PartRebuilder.
func (h *handler) RebuildAllowed() bool { return h.table != nil && h.rebuild }

// ResetPart implements feature.PartRebuilder: it removes the table's
// records.
func (h *handler) ResetPart(ctx context.Context) error {
	if h.table == nil {
		return errors.New("records: only a table can be reset")
	}
	if h.typed != nil {
		// The records of version 1 stay.
		return h.typed.ResetDeclaredTable(ctx, h.table.Name)
	}
	return h.store.DeleteRecords(ctx, h.table.Name)
}

// HandleBlock implements feature.BlockHandler: every log of a declared
// table becomes a record. A log of a declared contract and event that does
// not decode (a contract emitting the event with other indexed arguments)
// is skipped with a warning rather than stopping indexing.
func (h *handler) HandleBlock(ctx context.Context, b *feature.Block) error {
	for _, receipt := range b.Receipts {
		for _, l := range receipt.Logs {
			for _, t := range h.plan.Match(l) {
				if h.table != nil && t != h.table {
					continue
				}
				save := h.save
				if h.typed != nil {
					save = h.saveRow
				}
				if err := save(ctx, b.Model, t, l); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (h *handler) save(ctx context.Context, b *model.Block, t *declared.TablePlan, l *model.Log) error {
	fields, err := t.Decode(l)
	if err != nil {
		h.skipUndecoded(t, l, err)
		return nil
	}
	r := &port.Record{Table: t.Name, BlockNumber: l.BlockNumber, BlockTime: b.Time, TxHash: l.TxHash,
		LogIndex: l.Index, Address: l.Address, Fields: fields}
	keys := make([]port.RecordKey, len(t.Keys))
	for i, k := range t.Keys {
		keys[i] = port.RecordKey{ID: declared.KeyID(k), Values: make([]string, len(k))}
		for j, f := range k {
			keys[i].Values[j] = fields[f]
		}
	}
	if err := h.store.SaveRecord(ctx, r, keys); err != nil {
		return fmt.Errorf("save record of table %s: %w", t.Name, err)
	}
	return nil
}

func (h *handler) skipUndecoded(t *declared.TablePlan, l *model.Log, err error) {
	h.logger.Warn("Skipping a log that does not decode as its table's event",
		zap.String("table", t.Name), zap.Uint64("block", l.BlockNumber), zap.Uint("log_index", l.Index), zap.Error(err))
}

// ErrTypedNotServed is returned for a lookup of a version 2 table: its rows
// are read through port.DeclaredTableStore.
var ErrTypedNotServed = errors.New("records: tables of v2 are not served as records yet")

// Plans are found by the storage they are served from, so the API of a
// chain finds its tables.
var attached sync.Map // storage -> *declared.Plan

// Attach makes plan the tables served from store.
func Attach(store any, plan *declared.Plan) { attached.Store(store, plan) }

// Lookup returns the tables served from store, nil when there are none.
func Lookup(store any) *declared.Plan {
	if v, ok := attached.Load(store); ok {
		return v.(*declared.Plan)
	}
	return nil
}

// Detach removes the tables of store.
func Detach(store any) { attached.Delete(store) }

// LookupRecords returns one page of a declared table's records whose fields
// have the given values for one of the table's declared keys, oldest first.
// Values are normalized as records store them. store is the storage the
// tables are served from (a route's or GraphQL extension's).
func LookupRecords(ctx context.Context, store any, table string, values map[string]string, page port.Page) ([]*port.Record, string, error) {
	tables := Lookup(store)
	if tables == nil {
		return nil, "", errors.New("records: no declared tables (features.records)")
	}
	t, ok := tables.Table(table)
	if !ok {
		return nil, "", fmt.Errorf("records: no table %s is declared", table)
	}
	if t.Typed != nil {
		return nil, "", ErrTypedNotServed
	}
	id, normalized, err := t.Lookup(values)
	if err != nil {
		return nil, "", err
	}
	rs, ok := store.(port.RecordReader)
	if !ok {
		return nil, "", errors.New("records: the storage keeps no records")
	}
	return rs.ListRecordsByKey(ctx, table, port.RecordKey{ID: id, Values: normalized}, page)
}
