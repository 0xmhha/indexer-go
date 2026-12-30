package app

import (
	"fmt"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/features/records"
	"github.com/0xmhha/indexer-go/pkg/query"
	"github.com/0xmhha/indexer-go/pkg/storage/postgres"
)

// The database tables of the declared tables of version 2
// (features.records.v2) are extensions of the PostgreSQL store, created
// when it opens, and join the core tables in its query catalog.

// declaredTables returns the store options the records section of cfg asks
// for, with the overrides of the features; nil without version 2 tables. It
// refuses what cannot keep them.
func declaredTables(cfg *config.Config, overrides map[string]bool) (func(*postgres.Options), error) {
	if !overrides[records.Name] {
		return nil, nil
	}
	plan, rebuild, err := records.Declaration(cfg.FeatureSettings)
	if err != nil {
		return nil, err
	}
	if len(plan.Tables) == 0 || plan.Tables[0].Typed == nil {
		return nil, nil
	}
	if !usesPostgres(&cfg.Database) {
		return nil, records.ErrNeedPostgres
	}
	if cfg.Source.Execution != nil {
		return nil, fmt.Errorf("features.%s: declared tables v2 do not run with source.execution", records.Name)
	}
	var extensions []postgres.Extension
	var tables []query.Table
	var joins []query.Join
	for _, t := range plan.Tables {
		schema, err := t.Schema()
		if err != nil {
			return nil, err
		}
		ddl, err := schema.DDL()
		if err != nil {
			return nil, err
		}
		extensions = append(extensions, postgres.Extension{Namespace: schema.Name, Rebuildable: rebuild[t.Name], SingleTable: true,
			Migrations: []postgres.ExtensionMigration{{Version: 1, Name: "table", Statements: []string{ddl}}}})
		table, tableJoins := declaredCatalog(schema)
		tables, joins = append(tables, table), append(joins, tableJoins...)
	}
	core, err := query.CoreCatalog()
	if err != nil {
		return nil, err
	}
	catalog, err := core.Extend(tables, joins)
	if err != nil {
		return nil, fmt.Errorf("features.%s: %w", records.Name, err)
	}
	return func(o *postgres.Options) { o.Extensions, o.Catalog = extensions, catalog }, nil
}

// validateDeclaredTables is declaredTables' refusals, for every chain the
// configuration indexes.
func validateDeclaredTables(cfg *config.Config) error {
	chains := []*config.Config{cfg}
	if cfg.MultiChainMode() {
		chains = chains[:0]
		for _, cc := range cfg.MultiChain.Chains {
			chain := *cfg
			chain.Features = chainFeatures(cfg.Features, cc.Features)
			chains = append(chains, &chain)
		}
	}
	for _, c := range chains {
		if _, err := declaredTables(c, c.FeatureOverrides()); err != nil {
			return err
		}
	}
	return nil
}

// declaredCatalog describes a declared table to pkg/query, with its joins to
// the block and the transaction of a row. Columns of values of any size are
// selected only.
func declaredCatalog(s *declared.TableSchema) (query.Table, []query.Join) {
	table := query.Table{Name: s.Name, UniqueKeys: [][]string{s.PrimaryKey}}
	for _, c := range s.Columns {
		kind := records.ColumnKind(c.Type)
		opaque := kind == query.KindText || kind == query.KindJSON || kind == query.KindBytes && c.Bytes == 0
		column := query.Column{Name: c.Name, Kind: kind, Opaque: opaque}
		table.Columns = append(table.Columns, column)
	}
	join := func(suffix, column, right, rightColumn string) query.Join {
		return query.Join{Name: s.Name + suffix, Left: s.Name, Right: right,
			On: []query.ColumnPair{{Left: column, Right: rightColumn}}}
	}
	return table, []query.Join{join("_block", "block_number", "blocks", "number"), join("_transaction", "tx_hash", "transactions", "hash")}
}
