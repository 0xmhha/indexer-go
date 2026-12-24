package jsonrpc

// How a block, a transaction or a receipt is read with its receipts and
// written in the version 2 JSON form (pkg/core/model/jsonv2).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// errBlockMoved means two reads disagreed about the block of a transaction
// twice: a reorganization ran between them and the store has no snapshot.
var errBlockMoved = errors.New("jsonrpc: the block changed while it was read")

// readAttempts is how often a value is read while its parts name different
// blocks.
const readAttempts = 2

// blockResult answers the block read returns, with transaction objects when
// full and hashes otherwise, or null when there is none.
func (h *Handler) blockResult(ctx context.Context, read func(context.Context) (*model.Block, error), full bool) (json.RawMessage, *Error) {
	for range readAttempts {
		block, err := read(ctx)
		if errors.Is(err, port.ErrNotFound) {
			return nullResult(), nil
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to get block", err)
		}
		options := jsonv2.BlockOptions{FullTransactions: full}
		if full && len(block.Transactions) > 0 {
			hashes := make([]common.Hash, len(block.Transactions))
			for i, tx := range block.Transactions {
				hashes[i] = tx.Hash
			}
			receipts, rpcErr := h.readReceipts(ctx, hashes)
			if rpcErr != nil {
				return nil, rpcErr
			}
			if anotherBlock(block.Hash, receipts...) {
				continue
			}
			options.Receipts = receipts
		}
		raw, err := jsonv2.Block(block, options)
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to encode block", err,
				zap.Uint64("block", block.Number))
		}
		return raw, nil
	}
	return nil, InternalFailure(ctx, h.logger, "failed to get block", errBlockMoved)
}

// transactionResult answers the transaction with hash, or null when there is
// none. Without its receipt it has no price paid.
func (h *Handler) transactionResult(ctx context.Context, hash common.Hash) (json.RawMessage, *Error) {
	tx, location, receipt, rpcErr := h.readMined(ctx, hash)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if tx == nil {
		return nullResult(), nil
	}
	raw, err := jsonv2.Transaction(tx, &jsonv2.Location{
		BlockHash:   location.BlockHash,
		BlockNumber: location.BlockHeight,
		Index:       uint(location.TxIndex),
	}, receipt)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to encode transaction", err,
			zap.Stringer("hash", hash))
	}
	return raw, nil
}

// receiptResult answers the receipt of the transaction with hash, or null
// when the transaction or its receipt is not stored.
func (h *Handler) receiptResult(ctx context.Context, hash common.Hash) (json.RawMessage, *Error) {
	tx, _, receipt, rpcErr := h.readMined(ctx, hash)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if tx == nil || receipt == nil {
		return nullResult(), nil
	}
	raw, err := jsonv2.Receipt(receipt, tx)
	if err != nil {
		return nil, InternalFailure(ctx, h.logger, "failed to encode receipt", err,
			zap.Stringer("hash", hash))
	}
	return raw, nil
}

// latestHeight returns the latest indexed height, and false when nothing is
// indexed.
func (h *Handler) latestHeight(ctx context.Context) (uint64, bool, *Error) {
	height, err := h.storage.GetLatestHeight(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, InternalFailure(ctx, h.logger, "failed to get latest height", err)
	}
	return height, true, nil
}

// readMined reads a transaction, its place and its receipt, which agree on
// the block. The transaction is nil when there is none, the receipt when it
// is not stored.
func (h *Handler) readMined(ctx context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, *model.Receipt, *Error) {
	for range readAttempts {
		tx, location, err := h.storage.GetTransaction(ctx, hash)
		if errors.Is(err, port.ErrNotFound) {
			return nil, nil, nil, nil
		}
		if err != nil {
			return nil, nil, nil, InternalFailure(ctx, h.logger, "failed to get transaction", err,
				zap.Stringer("hash", hash))
		}
		receipts, rpcErr := h.readReceipts(ctx, []common.Hash{hash})
		if rpcErr != nil {
			return nil, nil, nil, rpcErr
		}
		var receipt *model.Receipt
		if len(receipts) > 0 {
			receipt = receipts[0]
		}
		// The place is where the transaction was: another one may be there now.
		if tx.Hash == hash && !anotherBlock(location.BlockHash, receipt) {
			return tx, location, receipt, nil
		}
	}
	return nil, nil, nil, InternalFailure(ctx, h.logger, "failed to get transaction", errBlockMoved,
		zap.Stringer("hash", hash))
}

// readReceipts returns the receipts of hashes in their order, with nil for
// one that is not stored.
func (h *Handler) readReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, *Error) {
	receipts, err := h.storage.GetReceipts(ctx, hashes)
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return nil, InternalFailure(ctx, h.logger, "failed to get receipts", err)
	}
	if len(receipts) != 0 && len(receipts) != len(hashes) {
		return nil, InternalFailure(ctx, h.logger, "failed to get receipts",
			fmt.Errorf("%d receipts for %d transactions", len(receipts), len(hashes)))
	}
	return receipts, nil
}

// anotherBlock reports whether a receipt names a block other than hash. A
// receipt without a block hash names none.
func anotherBlock(hash common.Hash, receipts ...*model.Receipt) bool {
	for _, r := range receipts {
		if r != nil && r.BlockHash != (common.Hash{}) && r.BlockHash != hash {
			return true
		}
	}
	return false
}
