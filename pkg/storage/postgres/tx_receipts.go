package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// SetReceipt implements port.BlockWriter.
func (s *TxReceiptLogRepo) SetReceipt(ctx context.Context, r *model.Receipt) error {
	if r == nil {
		return fmt.Errorf("receipt cannot be nil")
	}
	data, err := model.EncodeReceipt(r)
	if err != nil {
		return fmt.Errorf("encode receipt %s: %w", r.TxHash.Hex(), err)
	}
	var contract []byte
	if r.ContractAddress != nil {
		contract = r.ContractAddress.Bytes()
	}
	if err := s.write(); err != nil {
		return err
	}
	err = s.execLater(ctx, `INSERT INTO receipts (tx_hash, block_number, tx_index, block_hash, status, contract_address, data, gas_used)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tx_hash) DO UPDATE SET block_number = EXCLUDED.block_number, tx_index = EXCLUDED.tx_index,
			block_hash = EXCLUDED.block_hash, status = EXCLUDED.status, contract_address = EXCLUDED.contract_address, data = EXCLUDED.data,
			gas_used = EXCLUDED.gas_used`,
		r.TxHash.Bytes(), i64(r.BlockNumber), int64(r.TxIndex), r.BlockHash.Bytes(), i64(r.Status), contract, data, receiptGasUsed(r))
	if err != nil {
		return fmt.Errorf("store receipt %s: %w", r.TxHash.Hex(), err)
	}
	return nil
}

// GetTransaction implements port.BlockReader.
func (s *TxReceiptLogRepo) GetTransaction(ctx context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, error) {
	var (
		data      []byte
		number    int64
		index     int32
		blockHash []byte
	)
	err := s.q(ctx).QueryRow(ctx, "SELECT data, block_number, tx_index, block_hash FROM exec_visible_transactions WHERE hash = $1", hash.Bytes()).
		Scan(&data, &number, &index, &blockHash)
	if err != nil {
		return nil, nil, notFound(err)
	}
	tx, err := model.DecodeTransaction(data)
	if err != nil {
		return nil, nil, err
	}
	return tx, &port.TxLocation{BlockHeight: uint64(number), TxIndex: uint64(index), BlockHash: common.BytesToHash(blockHash)}, nil
}

// GetReceipt implements port.BlockReader.
func (s *TxReceiptLogRepo) GetReceipt(ctx context.Context, hash common.Hash) (*model.Receipt, error) {
	var data []byte
	if err := s.q(ctx).QueryRow(ctx, "SELECT data FROM exec_visible_receipts WHERE tx_hash = $1", hash.Bytes()).Scan(&data); err != nil {
		return nil, notFound(err)
	}
	return model.DecodeReceipt(data)
}

// maxHashesPerQuery caps how many hashes one batch lookup sends in its
// ANY($1) array. Larger inputs are read in several queries so a single
// statement and its parameter stay bounded.
const maxHashesPerQuery = 10000

// hashChunks splits hashes into slices of at most maxHashesPerQuery.
func hashChunks(hashes []common.Hash) [][]common.Hash {
	var chunks [][]common.Hash
	for len(hashes) > maxHashesPerQuery {
		chunks = append(chunks, hashes[:maxHashesPerQuery])
		hashes = hashes[maxHashesPerQuery:]
	}
	if len(hashes) > 0 {
		chunks = append(chunks, hashes)
	}
	return chunks
}

func hashBytes(hashes []common.Hash) [][]byte {
	out := make([][]byte, len(hashes))
	for i, h := range hashes {
		out[i] = h.Bytes()
	}
	return out
}

// storedTransaction is one row of a batch transaction lookup.
type storedTransaction struct {
	data      []byte
	number    int64
	index     int32
	blockHash []byte
}

// GetTransactions implements port.Reader: one query per maxHashesPerQuery
// hashes. Items are in input order; an unreadable hash leaves a nil item
// and the error returned is the one of the lowest input index. A failed
// query leaves every item nil.
func (s *TxReceiptLogRepo) GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	txs := make([]*model.Transaction, len(hashes))
	locs := make([]*port.TxLocation, len(hashes))
	var first error
	offset := 0
	for _, chunk := range hashChunks(hashes) {
		rows, err := s.q(ctx).Query(ctx, "SELECT hash, data, block_number, tx_index, block_hash FROM exec_visible_transactions WHERE hash = ANY($1)", hashBytes(chunk))
		var found map[common.Hash]storedTransaction
		if err == nil {
			found, err = collectStored(rows, func(r pgx.Rows) (common.Hash, storedTransaction, error) {
				var (
					hash []byte
					t    storedTransaction
				)
				err := r.Scan(&hash, &t.data, &t.number, &t.index, &t.blockHash)
				return common.BytesToHash(hash), t, err
			})
		}
		if err != nil {
			return make([]*model.Transaction, len(hashes)), make([]*port.TxLocation, len(hashes)), err
		}
		for i, h := range chunk {
			st, ok := found[h]
			if !ok {
				first = firstError(first, port.ErrNotFound)
				continue
			}
			tx, err := model.DecodeTransaction(st.data)
			if err != nil {
				first = firstError(first, err)
				continue
			}
			txs[offset+i] = tx
			locs[offset+i] = &port.TxLocation{BlockHeight: uint64(st.number), TxIndex: uint64(st.index), BlockHash: common.BytesToHash(st.blockHash)}
		}
		offset += len(chunk)
	}
	return txs, locs, first
}

// GetReceipts implements port.Reader, batched like GetTransactions, except
// that a read failure wins over ErrNotFound.
func (s *TxReceiptLogRepo) GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error) {
	out := make([]*model.Receipt, len(hashes))
	var first error
	offset := 0
	for _, chunk := range hashChunks(hashes) {
		rows, err := s.q(ctx).Query(ctx, "SELECT tx_hash, data FROM exec_visible_receipts WHERE tx_hash = ANY($1)", hashBytes(chunk))
		var found map[common.Hash][]byte
		if err == nil {
			found, err = collectStored(rows, func(r pgx.Rows) (common.Hash, []byte, error) {
				var hash, data []byte
				err := r.Scan(&hash, &data)
				return common.BytesToHash(hash), data, err
			})
		}
		if err != nil {
			return make([]*model.Receipt, len(hashes)), err
		}
		for i, h := range chunk {
			data, ok := found[h]
			if !ok {
				first = receiptBatchError(first, port.ErrNotFound)
				continue
			}
			r, err := model.DecodeReceipt(data)
			if err != nil {
				first = receiptBatchError(first, err)
				continue
			}
			out[offset+i] = r
		}
		offset += len(chunk)
	}
	return out, first
}

// firstError keeps the earlier of two errors: items are visited in input
// order, so the first one set is the lowest index.
func firstError(first, err error) error {
	if first != nil {
		return first
	}
	return err
}

// receiptBatchError keeps the error GetReceipts reports: the first one that
// is not ErrNotFound, else ErrNotFound.
func receiptBatchError(kept, err error) error {
	if kept == nil || (errors.Is(kept, port.ErrNotFound) && !errors.Is(err, port.ErrNotFound)) {
		return err
	}
	return kept
}

// collectStored reads every row into a map keyed by hash and closes rows.
func collectStored[V any](rows pgx.Rows, scan func(pgx.Rows) (common.Hash, V, error)) (map[common.Hash]V, error) {
	defer rows.Close()
	out := make(map[common.Hash]V)
	for rows.Next() {
		h, v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out[h] = v
	}
	return out, rows.Err()
}

// GetReceiptsByBlockHash implements port.Reader.
func (s *TxReceiptLogRepo) GetReceiptsByBlockHash(ctx context.Context, blockHash common.Hash) ([]*model.Receipt, error) {
	var number int64
	if err := s.q(ctx).QueryRow(ctx, "SELECT number FROM exec_visible_blocks WHERE hash = $1 LIMIT 1", blockHash.Bytes()).Scan(&number); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("block %s: %w", blockHash.Hex(), port.ErrNotFound)
		}
		return nil, err
	}
	return s.GetReceiptsByBlockNumber(ctx, uint64(number))
}

// GetReceiptsByBlockNumber implements port.Reader: the receipts of the
// stored block's transactions, in transaction order.
func (s *TxReceiptLogRepo) GetReceiptsByBlockNumber(ctx context.Context, blockNumber uint64) ([]*model.Receipt, error) {
	rows, err := s.q(ctx).Query(ctx, `SELECT r.data FROM exec_visible_blocks b
		JOIN exec_visible_transactions t ON t.block_hash = b.hash AND t.block_number = b.number
		JOIN exec_visible_receipts r ON r.tx_hash = t.hash
		WHERE b.number = $1 ORDER BY t.tx_index`, i64(blockNumber))
	if err != nil {
		return nil, err
	}
	datas, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}
	out := make([]*model.Receipt, 0, len(datas))
	for _, d := range datas {
		r, err := model.DecodeReceipt(d)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// GetMissingReceipts implements port.Reader.
func (s *TxReceiptLogRepo) GetMissingReceipts(ctx context.Context, blockNumber uint64) ([]common.Hash, error) {
	rows, err := s.q(ctx).Query(ctx, `SELECT t.hash FROM exec_visible_blocks b
		JOIN exec_visible_transactions t ON t.block_hash = b.hash AND t.block_number = b.number
		WHERE b.number = $1 AND NOT EXISTS (SELECT 1 FROM exec_visible_receipts r WHERE r.tx_hash = t.hash)
		ORDER BY t.tx_index`, i64(blockNumber))
	if err != nil {
		return nil, err
	}
	return collectHashes(rows)
}

// HasTransaction implements port.Reader.
func (s *TxReceiptLogRepo) HasTransaction(ctx context.Context, hash common.Hash) (bool, error) {
	return s.exists(ctx, "SELECT EXISTS (SELECT 1 FROM exec_visible_transactions WHERE hash = $1)", hash.Bytes())
}

// HasReceipt implements port.Reader.
func (s *TxReceiptLogRepo) HasReceipt(ctx context.Context, hash common.Hash) (bool, error) {
	return s.exists(ctx, "SELECT EXISTS (SELECT 1 FROM exec_visible_receipts WHERE tx_hash = $1)", hash.Bytes())
}

func collectHashes(rows pgx.Rows) ([]common.Hash, error) {
	raw, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}
	out := make([]common.Hash, len(raw))
	for i, b := range raw {
		out[i] = common.BytesToHash(b)
	}
	return out, nil
}

// sendBatch runs queued statements and checks each result.
func sendBatch(ctx context.Context, q querier, b *pgx.Batch) error {
	if b.Len() == 0 {
		return nil
	}
	if p, ok := q.(pendingTx); ok {
		// In a block transaction: queued with its other writes.
		for _, qq := range b.QueuedQueries {
			p.t.queue(qq.SQL, qq.Arguments...)
		}
		return nil
	}
	sender, ok := q.(interface {
		SendBatch(context.Context, *pgx.Batch) pgx.BatchResults
	})
	if !ok {
		return fmt.Errorf("postgres: %T cannot send batches", q)
	}
	res := sender.SendBatch(ctx, b)
	for i := 0; i < b.Len(); i++ {
		if _, err := res.Exec(); err != nil {
			_ = res.Close()
			return err
		}
	}
	return res.Close()
}

func itoa(v int) string { return strconv.Itoa(v) }

// TxReceiptLogRepo serves the transaction, receipt and log ports. It shares
// the coordinator's pool and transaction helpers; newStore supplies the
// block reads it calls.
type TxReceiptLogRepo struct {
	*Pool4Coordinator
	blocks blockReader
	// relational reads the heights that hold a transaction type.
	relational port.RelationalReader
	// filterComplete remembers that every row holds the filter columns
	// (FilterColumnsComplete).
	filterComplete atomic.Bool
}

// blockReader is the block read GetLogs uses to bound a range by the indexed
// height (BlockRepo).
type blockReader interface {
	GetLatestHeight(ctx context.Context) (uint64, error)
}
