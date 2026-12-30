package ai

import (
	"context"
	"fmt"
	"math"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// The tables, joins and columns read through query.CoreCatalog.
const (
	tableAddressList = "address_transactions"
	tableTxs         = "transactions"
	tableReceipts    = "receipts"
	tableERC20       = "erc20_transfers"
	tableERC721      = "erc721_transfers"
	joinAddressTx    = "address_transaction"
	joinTxReceipt    = "transaction_receipt"
	columnBlock      = "block_number"
	columnFrom       = "from_addr"
	columnTo         = "to_addr"
)

func ref(table, column string) query.Ref { return query.Ref{Table: table, Column: column} }

func where(table, column string, op query.Operator, values ...query.Value) query.Filter {
	return query.Filter{Column: ref(table, column), Op: op, Values: values}
}

// blockValue is a block number as a bigint column takes it; a number past
// what the column holds bounds nothing more.
func blockValue(n uint64) query.Value { return query.Uint(min(n, math.MaxInt64)) }

// nativeSpec lists the last successful transactions indexed for node that
// move a value, within a block range, from the address index in its order
// (address, id). The index is filled in block order, so the newest entries
// are those of the latest blocks. A row whose value column was never filled
// is kept: the value is checked again after the read.
//
// The index does not hold the block, so a range is checked on the joined
// transaction. A bound that leaves nothing out (from 0, or to the answer's
// height) is not sent: the planner then has no other index to start from.
// A range that is sent lets it read the range's blocks instead and sort
// their matches.
func nativeSpec(node common.Address, direction Direction, fromBlock, toBlock, height uint64) query.Spec {
	id := ref(tableAddressList, "id")
	spec := query.Spec{
		Root:   tableAddressList,
		Select: []query.Ref{id, ref(tableAddressList, "tx_hash")},
		Joins:  []string{joinAddressTx, joinTxReceipt},
		Filters: []query.Filter{
			where(tableAddressList, "address", query.OpEqual, query.Bytes(node.Bytes())),
			where(tableReceipts, "status", query.OpEqual, query.Int(int64(model.ReceiptStatusSuccessful))),
		},
		AnyOf: []query.Filter{
			where(tableTxs, "value", query.OpAtLeast, query.Int(1)),
			where(tableTxs, "value", query.OpIsNull),
		},
		OrderBy: []query.Order{{Column: id, Descending: true}},
		Limit:   flowTransactionWindow,
	}
	if fromBlock > 0 {
		spec.Filters = append(spec.Filters, where(tableTxs, columnBlock, query.OpAtLeast, blockValue(fromBlock)))
	}
	if toBlock < height {
		spec.Filters = append(spec.Filters, where(tableTxs, columnBlock, query.OpAtMost, blockValue(toBlock)))
	}
	switch direction {
	case DirectionOut:
		spec.Filters = append(spec.Filters, where(tableTxs, columnFrom, query.OpEqual, query.Bytes(node.Bytes())))
	case DirectionIn:
		spec.Filters = append(spec.Filters, where(tableTxs, columnTo, query.OpEqual, query.Bytes(node.Bytes())))
	}
	return spec
}

// transferSpec lists the newest transfers of a transfer table that node sent,
// or received, within a block range. amountColumn is value or token_id; a
// value of zero moves nothing and is filtered out, so that it takes no place
// of the window. The order is that of the index on the side's column, read
// backwards.
func transferSpec(table, amountColumn string, node common.Address, sent bool, fromBlock, toBlock uint64, limit int) query.Spec {
	side := columnTo
	if sent {
		side = columnFrom
	}
	spec := query.Spec{
		Root: table,
		Select: []query.Ref{ref(table, "contract"), ref(table, columnFrom), ref(table, columnTo), ref(table, amountColumn),
			ref(table, columnBlock), ref(table, "log_index"), ref(table, "tx_hash")},
		Filters: []query.Filter{
			where(table, side, query.OpEqual, query.Bytes(node.Bytes())),
			where(table, columnBlock, query.OpAtLeast, blockValue(fromBlock)),
			where(table, columnBlock, query.OpAtMost, blockValue(toBlock)),
		},
		OrderBy: []query.Order{
			{Column: ref(table, columnBlock), Descending: true},
			{Column: ref(table, "log_index"), Descending: true},
			{Column: ref(table, "tx_hash"), Descending: true},
		},
		Limit: limit,
	}
	if amountColumn == "value" {
		spec.Filters = append(spec.Filters, where(table, amountColumn, query.OpAtLeast, query.Int(1)))
	}
	return spec
}

// transferRow is one row of transferSpec; amount is the value of an ERC-20
// transfer or the token id of an ERC-721 one.
type transferRow struct {
	token, from, to common.Address
	amount          *big.Int
	block           uint64
}

func queryTransfers(ctx context.Context, r port.RelationalReader, spec query.Spec) ([]transferRow, bool, error) {
	rows, next, err := r.QueryRows(ctx, spec)
	if err != nil {
		return nil, false, fmt.Errorf("query token transfers: %w", err)
	}
	out := make([]transferRow, len(rows))
	for i, row := range rows {
		out[i] = transferRow{token: common.BytesToAddress(row[0].Bytes), from: common.BytesToAddress(row[1].Bytes),
			to: common.BytesToAddress(row[2].Bytes), amount: row[3].Numeric, block: uint64(max(row[4].Int, 0))}
	}
	return out, next != "", nil
}

// queryNative runs nativeSpec and returns the listed transactions.
func queryNative(ctx context.Context, r port.RelationalReader, spec query.Spec) ([]common.Hash, bool, error) {
	rows, next, err := r.QueryRows(ctx, spec)
	if err != nil {
		return nil, false, fmt.Errorf("query native transfers: %w", err)
	}
	hashes := make([]common.Hash, len(rows))
	for i, row := range rows {
		hashes[i] = common.BytesToHash(row[1].Bytes)
	}
	return hashes, next != "", nil
}
