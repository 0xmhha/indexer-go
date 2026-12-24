package postgres

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

var (
	_ port.Reader = (*Store)(nil)
	_ port.Writer = (*Store)(nil)
)

// metaLatestHeight is the meta row of the indexed-height cursor.
const metaLatestHeight = "latest_height"

// metaTransactionCount is the meta row of the number of stored
// transactions, kept by SetBlock (GetTransactionCount).
const metaTransactionCount = "transaction_count"

// SetBlock implements port.BlockWriter: the block (with its transactions)
// and every transaction with its location.
func (s *BlockRepo) SetBlock(ctx context.Context, b *model.Block) error {
	if b == nil {
		return fmt.Errorf("block cannot be nil")
	}
	data, err := model.EncodeBlock(b)
	if err != nil {
		return fmt.Errorf("encode block %d: %w", b.Number, err)
	}
	return s.inTx(ctx, func(q querier) error {
		if err := writeBlockRow(ctx, q, b, data, false); err != nil {
			return err
		}
		return writeBlockTransactions(ctx, q, b, false)
	})
}

// writeBlockRow and writeBlockTransactions preserve SetBlock's atomic legacy
// behavior and let execution queues own the two tables independently.
func writeBlockRow(ctx context.Context, q querier, b *model.Block, data []byte, immutable bool) error {
	guard := ""
	if immutable {
		guard = " WHERE blocks.hash=EXCLUDED.hash AND blocks.data=EXCLUDED.data"
	}
	tag, err := q.Exec(ctx, `INSERT INTO blocks(number,hash,parent_hash,time,miner,data) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(number) DO UPDATE SET hash=EXCLUDED.hash,parent_hash=EXCLUDED.parent_hash,time=EXCLUDED.time,miner=EXCLUDED.miner,data=EXCLUDED.data`+guard, i64(b.Number), b.Hash.Bytes(), b.ParentHash.Bytes(), i64(b.Time), b.Miner.Bytes(), data)
	if err != nil {
		return fmt.Errorf("store block %d: %w", b.Number, err)
	}
	if immutable && tag.RowsAffected() != 1 {
		return port.ErrExecutionConflict
	}
	return nil
}
func writeBlockTransactions(ctx context.Context, q querier, b *model.Block, immutable bool) error {
	if len(b.Transactions) == 0 {
		return nil
	}
	var hashes, froms, tos, datas, selectors [][]byte
	var indexes, kinds []int32
	var values []pgtype.Numeric
	for i, tx := range b.Transactions {
		data, err := model.EncodeTransaction(tx)
		if err != nil {
			return fmt.Errorf("encode transaction %d of block %d: %w", i, b.Number, err)
		}
		var to []byte
		if tx.To != nil {
			to = tx.To.Bytes()
		}
		kind, value, selector := transactionFilterColumns(tx)
		kinds = append(kinds, kind)
		values = append(values, value)
		selectors = append(selectors, selector)
		hashes = append(hashes, tx.Hash.Bytes())
		froms = append(froms, tx.From.Bytes())
		tos = append(tos, to)
		datas = append(datas, data)
		indexes = append(indexes, int32(i))
	}
	guard := ""
	if immutable {
		guard = " WHERE transactions.block_number=EXCLUDED.block_number AND transactions.block_hash=EXCLUDED.block_hash AND transactions.tx_index=EXCLUDED.tx_index AND transactions.data=EXCLUDED.data"
	}
	var written, added int64
	err := q.QueryRow(ctx, `WITH written AS(
 INSERT INTO transactions(hash,block_number,tx_index,block_hash,from_addr,to_addr,data,tx_type,value,method_selector)
 SELECT h,$2,i,$3,f,t,d,k,v,s FROM unnest($1::bytea[],$4::integer[],$5::bytea[],$6::bytea[],$7::bytea[],$8::integer[],$9::numeric[],$10::bytea[]) AS x(h,i,f,t,d,k,v,s)
 ON CONFLICT(hash) DO UPDATE SET block_number=EXCLUDED.block_number,tx_index=EXCLUDED.tx_index,block_hash=EXCLUDED.block_hash,from_addr=EXCLUDED.from_addr,to_addr=EXCLUDED.to_addr,data=EXCLUDED.data,tx_type=EXCLUDED.tx_type,value=EXCLUDED.value,method_selector=EXCLUDED.method_selector`+guard+`
 RETURNING xmax=0 AS inserted) SELECT count(*),count(*) FILTER(WHERE inserted) FROM written`, hashes, i64(b.Number), b.Hash.Bytes(), indexes, froms, tos, datas, kinds, values, selectors).Scan(&written, &added)
	if err != nil {
		return fmt.Errorf("store transactions of block %d: %w", b.Number, err)
	}
	if immutable && written != int64(len(b.Transactions)) {
		return port.ErrExecutionConflict
	}
	if added == 0 {
		return nil
	}
	_, err = q.Exec(ctx, `INSERT INTO meta(name,value) VALUES($1,int8send($2::bigint)) ON CONFLICT(name) DO UPDATE SET value=int8send(('x'||encode(meta.value,'hex'))::bit(64)::bigint+$2::bigint)`, metaTransactionCount, added)
	return err
}

// GetBlock implements port.BlockReader.
func (s *BlockRepo) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	return s.blockWhere(ctx, "number = $1", i64(height))
}

// GetBlockByHash implements port.BlockReader.
func (s *BlockRepo) GetBlockByHash(ctx context.Context, hash common.Hash) (*model.Block, error) {
	return s.blockWhere(ctx, "hash = $1", hash.Bytes())
}

func (s *BlockRepo) blockWhere(ctx context.Context, where string, arg any) (*model.Block, error) {
	var data []byte
	if err := s.q(ctx).QueryRow(ctx, "SELECT data FROM exec_visible_blocks WHERE "+where+" LIMIT 1", arg).Scan(&data); err != nil {
		return nil, notFound(err)
	}
	if finish := observeDecode(ctx); finish != nil {
		defer finish()
	}
	return model.DecodeBlock(data)
}

// GetBlockTimes implements port.BlockTimeReader.
func (s *BlockRepo) GetBlockTimes(ctx context.Context, heights []uint64) (map[uint64]uint64, error) {
	if len(heights) > port.MaxBlockTimeHeights {
		return nil, port.ErrBatchTooLarge
	}
	out := make(map[uint64]uint64, len(heights))
	if len(heights) == 0 {
		return out, nil
	}
	// Heights are stored as i64 writes them, so they are matched the same way.
	numbers := make([]int64, len(heights))
	for i, h := range heights {
		numbers[i] = i64(h)
	}
	rows, err := s.q(ctx).Query(ctx, "SELECT number, time FROM exec_visible_blocks WHERE number = ANY($1)", numbers)
	if err != nil {
		return nil, err
	}
	var number, time int64
	if _, err := pgx.ForEachRow(rows, []any{&number, &time}, func() error {
		out[uint64(number)] = uint64(time)
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// GetBlocks implements port.BlockReader.
func (s *BlockRepo) GetBlocks(ctx context.Context, start, end uint64) ([]*model.Block, error) {
	if start > end {
		return nil, nil
	}
	rows, err := s.q(ctx).Query(ctx, "SELECT data FROM exec_visible_blocks WHERE number BETWEEN $1 AND $2 ORDER BY number", i64(start), i64(end))
	if err != nil {
		return nil, err
	}
	datas, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return nil, err
	}
	if finish := observeDecode(ctx); finish != nil {
		defer finish()
	}
	out := make([]*model.Block, 0, len(datas))
	for _, d := range datas {
		b, err := model.DecodeBlock(d)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

// GetLatestHeight implements port.Reader.
func (s *BlockRepo) GetLatestHeight(ctx context.Context) (uint64, error) {
	v, err := s.metaUint(ctx, metaLatestHeight)
	if err != nil {
		return 0, err
	}
	return v, nil
}

// SetLatestHeight implements port.Writer.
func (s *BlockRepo) SetLatestHeight(ctx context.Context, height uint64) error {
	return s.setMetaUint(ctx, metaLatestHeight, height)
}

// metaUint reads an 8-byte meta value; port.ErrNotFound when absent.
func (s *Pool4Coordinator) metaUint(ctx context.Context, name string) (uint64, error) {
	var v []byte
	if err := s.q(ctx).QueryRow(ctx, "SELECT value FROM exec_public_meta WHERE name = $1", name).Scan(&v); err != nil {
		return 0, notFound(err)
	}
	if len(v) != 8 {
		return 0, fmt.Errorf("meta %s has %d bytes, want 8", name, len(v))
	}
	return binary.BigEndian.Uint64(v), nil
}

func (s *Pool4Coordinator) setMetaUint(ctx context.Context, name string, v uint64) error {
	if err := s.write(); err != nil {
		return err
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	err := s.execLater(ctx, `INSERT INTO meta (name, value) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET value = EXCLUDED.value`, name, b[:])
	return err
}

// HasBlock implements port.Reader.
func (s *BlockRepo) HasBlock(ctx context.Context, height uint64) (bool, error) {
	return s.exists(ctx, "SELECT EXISTS (SELECT 1 FROM exec_visible_blocks WHERE number = $1)", i64(height))
}

func (s *Pool4Coordinator) exists(ctx context.Context, sql string, args ...any) (bool, error) {
	var ok bool
	err := s.q(ctx).QueryRow(ctx, sql, args...).Scan(&ok)
	return ok, err
}

// DeleteBlock implements port.Writer: the block and its hash and time
// entries; its transactions and receipts stay, as in the Pebble store.
func (s *BlockRepo) DeleteBlock(ctx context.Context, height uint64) error {
	if err := s.write(); err != nil {
		return err
	}
	err := s.execLater(ctx, "DELETE FROM blocks WHERE number = $1", i64(height))
	return err
}

// BlockRepo serves the block ports: writing and reading blocks, the indexed
// height, the latest block window and the indexing progress page. It shares
// the coordinator's pool and transaction helpers and holds no state of its
// own.
type BlockRepo struct {
	*Pool4Coordinator
}
