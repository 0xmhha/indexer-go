package postgres

import (
	"context"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// AddTransactionToAddressIndex implements port.Writer.
func (s *AddressRepo) AddTransactionToAddressIndex(ctx context.Context, addr common.Address, txHash common.Hash) error {
	if err := s.write(); err != nil {
		return err
	}
	err := s.execLater(ctx, "INSERT INTO address_transactions (address, tx_hash) VALUES ($1, $2)", addr.Bytes(), txHash.Bytes())
	return err
}

// GetTransactionsByAddress implements port.Reader.
func (s *AddressRepo) GetTransactionsByAddress(ctx context.Context, addr common.Address, page port.Page) ([]common.Hash, string, error) {
	return s.transactionsByAddress(ctx, addr, false, page)
}

// GetTransactionsByAddressNewestFirst implements port.AddressTransactionsNewestFirst.
func (s *AddressRepo) GetTransactionsByAddressNewestFirst(ctx context.Context, addr common.Address, page port.Page) ([]common.Hash, string, error) {
	return s.transactionsByAddress(ctx, addr, true, page)
}

func (s *AddressRepo) transactionsByAddress(ctx context.Context, addr common.Address, newestFirst bool, page port.Page) ([]common.Hash, string, error) {
	list, cmp, order := "addrtx:"+addr.Hex(), ">", "id"
	if newestFirst {
		list, cmp, order = "addrtx-desc:"+addr.Hex(), "<", "id DESC"
	}
	after, err := decodeCursor(list, page.After, 1)
	if err != nil {
		return nil, "", err
	}
	limit := pageLimit(page, false)
	where, args := "address = $1", []any{addr.Bytes()}
	if after != nil {
		id, err := strconv.ParseInt(after[0], 10, 64)
		if err != nil {
			return nil, "", port.ErrInvalidCursor
		}
		where, args = where+" AND id "+cmp+" $2", append(args, id)
	}
	sql := "SELECT id, tx_hash FROM address_transactions WHERE " + where + " ORDER BY " + order + limitClause(page, limit, &args)
	rows, err := s.q(ctx).Query(ctx, sql, args...)
	if err != nil {
		return nil, "", err
	}
	type item struct {
		ID     int64
		TxHash []byte
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if err != nil {
		return nil, "", err
	}
	items, more := trimPage(items, limit)
	next := ""
	if more {
		next = encodeCursor(list, strconv.FormatInt(items[len(items)-1].ID, 10))
	}
	out := make([]common.Hash, len(items))
	for i, it := range items {
		out[i] = common.BytesToHash(it.TxHash)
	}
	return out, next, nil
}
