package postgres

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// DeclaredRepo keeps the declared tables of version 2, each the extension of
// the namespace declared_<name>.
type DeclaredRepo struct {
	*Pool4Coordinator
	relational *RelationalRepo
}

var _ port.DeclaredTableStore = (*Store)(nil)

// declaredResetLockTimeout bounds the wait of a table rebuild for the
// readers of the table.
const declaredResetLockTimeout = "5s"

// declaredFixed are the columns every declared table begins with.
var declaredFixed = []string{"block_number", "log_index", "tx_hash", "address", "block_time"}

// declaredExtension returns the registered extension of a declared table.
func (s *Pool4Coordinator) declaredExtension(table string) (Extension, error) {
	namespace := port.DeclaredTablePrefix + table
	i := slices.IndexFunc(s.extensions, func(e Extension) bool { return e.Namespace == namespace })
	if i < 0 {
		return Extension{}, fmt.Errorf("postgres: declared table %q is not registered: %w", table, port.ErrInvalidData)
	}
	return s.extensions[i], nil
}

// current fails for a table whose stored form awaits its rebuild.
func (s *Pool4Coordinator) current(namespace string) error {
	if _, stale := s.stale.Load(namespace); stale {
		return fmt.Errorf("postgres: table %s is of an earlier definition and was not rebuilt: %w", namespace, port.ErrInvalidData)
	}
	return nil
}

// SaveDeclaredRow implements port.DeclaredTableStore.
func (s *DeclaredRepo) SaveDeclaredRow(ctx context.Context, row *port.DeclaredRow) error {
	if err := s.write(); err != nil {
		return err
	}
	e, err := s.declaredExtension(row.Table)
	if err != nil {
		return err
	}
	if err := s.current(e.Namespace); err != nil {
		return err
	}
	columns := slices.Clone(declaredFixed)
	args := []any{i64(row.BlockNumber), int64(row.LogIndex), row.TxHash.Bytes(), row.Address.Bytes(), i64(row.BlockTime)}
	casts := make([]string, len(args), len(args)+len(row.Fields))
	for _, f := range row.Fields {
		var arg any
		var cast string
		switch v := f.Value; f.Kind {
		case query.KindNumeric:
			if v.Numeric == nil {
				return fmt.Errorf("postgres: column %q has no number: %w", f.Column, port.ErrInvalidData)
			}
			arg, cast = v.Numeric.String(), "::numeric"
		case query.KindBytes:
			arg = v.Bytes
			if v.Bytes == nil {
				arg = []byte{}
			}
		case query.KindBool:
			arg = v.Bool
		case query.KindText:
			arg = v.Text
		case query.KindJSON:
			arg, cast = v.Text, "::jsonb"
		default:
			return fmt.Errorf("postgres: column %q has no kind: %w", f.Column, port.ErrInvalidData)
		}
		columns, args, casts = append(columns, f.Column), append(args, arg), append(casts, cast)
	}
	table, err := query.QuoteIdentifier(e.Namespace)
	if err != nil {
		return err
	}
	placeholders := make([]string, len(columns))
	for i, c := range columns {
		if columns[i], err = query.QuoteIdentifier(c); err != nil {
			return err
		}
		placeholders[i] = "$" + strconv.Itoa(i+1) + casts[i]
	}
	// DO NOTHING: a backfill meets rows the live blocks wrote, which it may
	// not update (undo_height_guard) and would write the same.
	return s.execLater(ctx, "INSERT INTO "+table+" ("+strings.Join(columns, ", ")+") VALUES ("+
		strings.Join(placeholders, ", ")+") ON CONFLICT (block_number, log_index) DO NOTHING", args...)
}

// ResetDeclaredTable implements port.DeclaredTableStore.
func (s *DeclaredRepo) ResetDeclaredTable(ctx context.Context, table string) error {
	if s.executionReadBound(ctx) {
		return port.ErrReadOnly
	}
	if err := s.write(); err != nil {
		return err
	}
	e, err := s.declaredExtension(table)
	if err != nil {
		return err
	}
	return s.inDDLTx(ctx, func(tx pgx.Tx) error {
		if err := s.recreateExtension(ctx, tx, e); err != nil {
			return fmt.Errorf("postgres: rebuild %s: %w", e.Namespace, err)
		}
		return nil
	})
}

// inDDLTx runs fn in the block transaction bound to ctx, after its queued
// writes, or in a transaction of its own.
func (s *Pool4Coordinator) inDDLTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if t := s.boundTx(ctx); t != nil {
		if err := t.flush(ctx); err != nil {
			return err
		}
		return fn(t.tx)
	}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, fn)
}

// recreateExtension drops the table of a declared extension with its undo
// records, runs its migrations again and records them, all in tx. Readers
// keep the old table until tx commits.
func (s *Pool4Coordinator) recreateExtension(ctx context.Context, tx pgx.Tx, e Extension) error {
	table, err := query.QuoteIdentifier(e.Namespace)
	if err != nil {
		return err
	}
	if err := lockForDDL(ctx, tx); err != nil {
		return err
	}
	before, err := schemaRelations(ctx, tx)
	if err != nil {
		return err
	}
	for _, statement := range []string{"DELETE FROM undo_log WHERE tbl = $1", "DELETE FROM undo_by_height WHERE tbl = $1",
		"DELETE FROM schema_extension_migrations WHERE namespace = $1"} {
		if _, err := tx.Exec(ctx, statement, e.Namespace); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "DROP TABLE IF EXISTS "+table); err != nil {
		return err
	}
	for _, m := range e.Migrations {
		for _, statement := range m.Statements {
			if _, err := tx.Exec(ctx, statement); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_extension_migrations (namespace, version, name, checksum) VALUES ($1, $2, $3, $4)",
			e.Namespace, m.Version, m.Name, checksum(m.Statements)); err != nil {
			return err
		}
	}
	if err := checkExtensionEffects(ctx, tx, e.Namespace, before); err != nil {
		return err
	}
	s.stale.Delete(e.Namespace)
	return nil
}

// ListDeclaredRows implements port.DeclaredTableStore.
func (s *DeclaredRepo) ListDeclaredRows(ctx context.Context, q port.DeclaredQuery) ([]*port.DeclaredRow, string, error) {
	name := port.DeclaredTablePrefix + q.Table
	if err := s.current(name); err != nil {
		return nil, "", err
	}
	tables := s.relational.catalog.Tables()
	i := slices.IndexFunc(tables, func(t query.Table) bool { return t.Name == name })
	if i < 0 {
		return nil, "", fmt.Errorf("%w: no declared table %q", query.ErrInvalidSpec, q.Table)
	}
	columns := tables[i].Columns
	spec := query.Spec{Root: name, After: q.After, Limit: q.Limit}
	for _, c := range columns {
		spec.Select = append(spec.Select, query.Ref{Table: name, Column: c.Name})
	}
	for _, f := range q.Filters {
		spec.Filters = append(spec.Filters, query.Filter{Column: query.Ref{Table: name, Column: f.Column}, Op: f.Op, Values: f.Values})
	}
	order := slices.Clone(q.OrderBy)
	for _, c := range []string{"block_number", "log_index"} {
		if !slices.Contains(order, c) {
			order = append(order, c)
		}
	}
	for _, c := range order {
		spec.OrderBy = append(spec.OrderBy, query.Order{Column: query.Ref{Table: name, Column: c}, Descending: q.Descending})
	}
	rows, next, err := s.relational.QueryRows(ctx, spec)
	if err != nil {
		return nil, "", err
	}
	out := make([]*port.DeclaredRow, len(rows))
	for n, row := range rows {
		r := &port.DeclaredRow{Table: q.Table}
		for j, c := range columns {
			switch v := row[j]; c.Name {
			case "block_number":
				r.BlockNumber = uint64(v.Int)
			case "log_index":
				r.LogIndex = uint(v.Int)
			case "tx_hash":
				r.TxHash = common.BytesToHash(v.Bytes)
			case "address":
				r.Address = common.BytesToAddress(v.Bytes)
			case "block_time":
				r.BlockTime = uint64(v.Int)
			default:
				r.Fields = append(r.Fields, port.DeclaredField{Column: c.Name, Kind: c.Kind, Value: v})
			}
		}
		out[n] = r
	}
	return out, next, nil
}
