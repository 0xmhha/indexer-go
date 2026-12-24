package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/0xmhha/indexer-go/internal/storage/history"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

var (
	_ history.ReceiptRangeReader = blockReads{}
	_ history.ReceiptRangeReader = (*Store)(nil)
)

// GetReceiptsByBlockRange implements history.ReceiptRangeReader with one
// statement: GetReceiptsByBlockNumber over the heights [from, to].
func (s *TxReceiptLogRepo) GetReceiptsByBlockRange(ctx context.Context, from, to uint64) (map[uint64][]*model.Receipt, error) {
	if to-from >= history.MaxReceiptRange { // also when to is below from
		return nil, port.ErrBatchTooLarge
	}
	rows, err := s.q(ctx).Query(ctx, `SELECT b.number, r.data FROM exec_visible_blocks b
		JOIN exec_visible_transactions t ON t.block_hash = b.hash AND t.block_number = b.number
		JOIN exec_visible_receipts r ON r.tx_hash = t.hash
		WHERE b.number BETWEEN $1 AND $2 ORDER BY b.number, t.tx_index`, i64(from), i64(to))
	if err != nil {
		return nil, err
	}
	type stored struct {
		number int64
		data   []byte
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (stored, error) {
		var r stored
		err := row.Scan(&r.number, &r.data)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	out := make(map[uint64][]*model.Receipt)
	for _, f := range found {
		r, err := model.DecodeReceipt(f.data)
		if err != nil {
			return nil, err
		}
		out[uint64(f.number)] = append(out[uint64(f.number)], r)
	}
	return out, nil
}
