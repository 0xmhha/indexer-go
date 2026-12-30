package records

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// skippedRows counts logs a version 2 table did not store. The table label
// is a configured name and the reason a declared.Refusal.
var skippedRows = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "indexer_declared_rows_skipped_total",
	Help: "Logs not stored in a declared table because a value is over its limits or cannot be stored",
}, []string{"table", "reason"})

// ColumnKind is the query kind of a column type of a declared table.
func ColumnKind(t declared.ColumnType) query.Kind { return columnKinds[t] }

var columnKinds = map[declared.ColumnType]query.Kind{
	declared.TypeBigint:  query.KindBigint,
	declared.TypeNumeric: query.KindNumeric,
	declared.TypeBytea:   query.KindBytes,
	declared.TypeBoolean: query.KindBool,
	declared.TypeText:    query.KindText,
	declared.TypeJSONB:   query.KindJSON,
}

// saveRow stores a log as a row of its version 2 table. A value the table
// cannot hold skips the row, before anything of it is written: a failed
// write would abort the block.
func (h *handler) saveRow(ctx context.Context, b *model.Block, t *declared.TablePlan, l *model.Log) error {
	values, err := t.Row(h.schema, l, *t.Typed)
	var refusal declared.Refusal
	if errors.As(err, &refusal) {
		skippedRows.WithLabelValues(t.Name, string(refusal)).Inc()
		if _, logged := h.warned.LoadOrStore(refusal, true); !logged {
			h.logger.Warn("Skipping logs a declared table cannot hold; this is logged once for each reason",
				zap.String("table", t.Name), zap.String("reason", string(refusal)),
				zap.Uint64("block", l.BlockNumber), zap.Uint("log_index", l.Index))
		}
		return nil
	}
	if err != nil {
		h.skipUndecoded(t, l, err)
		return nil
	}
	row := &port.DeclaredRow{Table: t.Name, BlockNumber: l.BlockNumber, BlockTime: b.Time, TxHash: l.TxHash,
		LogIndex: l.Index, Address: l.Address}
	for _, c := range h.schema.Columns {
		if c.Argument == "" {
			continue // the fixed columns, set above
		}
		f := port.DeclaredField{Column: c.Name, Kind: columnKinds[c.Type]}
		switch v := values[len(row.Fields)].(type) {
		case []byte:
			f.Value.Bytes = v
		case bool:
			f.Value.Bool = v
		case string:
			f.Value.Text = v
		case json.RawMessage:
			f.Value.Text = string(v)
		case *big.Int:
			f.Value.Numeric = v
		default:
			return fmt.Errorf("records: column %s of table %s has a %T", c.Name, t.Name, v)
		}
		row.Fields = append(row.Fields, f)
	}
	if err := h.typed.SaveDeclaredRow(ctx, row); err != nil {
		return fmt.Errorf("save row of table %s: %w", t.Name, err)
	}
	return nil
}
