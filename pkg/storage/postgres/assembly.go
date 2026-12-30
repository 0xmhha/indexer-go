package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The methods the application uses to assemble a store besides the ports
// (pkg/storage.Storage and the optional setters pkg/app looks for).

// SetLogger sets the logger of the store's warnings.
func (s *Pool4Coordinator) SetLogger(logger *zap.Logger) {
	if logger != nil {
		s.logger = logger
	}
}

// Compact does nothing: PostgreSQL reclaims space with autovacuum.
func (s *Pool4Coordinator) Compact(ctx context.Context, start, end []byte) error { return nil }

// ========== Genesis allocation ==========

// SetGenesisBalanceResolver enables the genesis lookup: GetAddressBalance
// answers an account with no balance recorded at or before an early block with
// the node's balance at block 0. The answer is not stored.
func (s *Pool4Coordinator) SetGenesisBalanceResolver(source port.BalanceSource) {
	s.genesis.Use(source)
}

// ========== Reindex ==========

// preservedTables keep their rows when chain data is cleared: contract
// verification (user data) and the outbox numbering and cursors, so events of the new indexing continue the sequence consumers
// have seen (as the Pebble store's Preserved keyspaces).
var preservedTables = map[string]bool{
	"abis": true, "contract_verifications": true,
	"outbox_sequence": true, "outbox_cursors": true,
	"capture_locks": true, "capture_records": true,
}

// schemaTables describe the schema, not data: they are never cleared (the
// schema version, the ledger of extension migrations, and the tables undone
// by height, migration 0012).
var schemaTables = map[string]bool{"schema_migrations": true, "schema_extension_migrations": true, "undo_by_height": true}

// ClearChainData deletes the indexed chain data for a reindex: every table
// except preservedTables, and the kv rows under kvPrefixes (the chain data
// keyspaces registered with pkg/storage). With all, the preserved tables
// (but the schema version) and every kv row go too, as clearing a Pebble
// data folder does. It returns the tables cleared.
func (s *Pool4Coordinator) ClearChainData(ctx context.Context, kvPrefixes []string, all bool) ([]string, error) {
	if err := s.write(); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND c.relkind = 'r' ORDER BY c.relname`)
	if err != nil {
		return nil, err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		keep := schemaTables[name] || (preservedTables[name] && !all)
		if !keep && name != "kv" {
			tables = append(tables, name)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	err = s.inTx(ctx, func(q querier) error {
		if _, err := q.Exec(ctx, "SELECT pg_advisory_xact_lock("+executionLockSQL+")"); err != nil {
			return err
		}
		if err := refuseIngressReset(ctx, q); err != nil {
			return err
		}
		if len(tables) > 0 {
			quoted := make([]string, len(tables))
			for i, t := range tables {
				// Identifiers cannot be bound as values. Quote each component
				// with the driver, including catalog names containing quotes.
				quoted[i] = pgx.Identifier{s.schema, t}.Sanitize()
			}
			if _, err := q.Exec(ctx, "TRUNCATE "+strings.Join(quoted, ", ")); err != nil {
				return fmt.Errorf("truncate chain data: %w", err)
			}
		}
		if all {
			kvPrefixes = []string{""} // every key
		}
		for _, p := range kvPrefixes {
			if end := prefixEnd([]byte(p)); end != nil {
				_, err = q.Exec(ctx, "DELETE FROM kv WHERE key >= $1 AND key < $2", []byte(p), end)
			} else {
				_, err = q.Exec(ctx, "DELETE FROM kv WHERE key >= $1", []byte(p))
			}
			if err != nil {
				return fmt.Errorf("delete kv prefix %q: %w", p, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return append(tables, "kv"), nil
}
