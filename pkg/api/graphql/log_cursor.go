package graphql

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// errInvalidListCursor answers a pagination.after that does not name an item
// of the list asked for.
var errInvalidListCursor = errors.New("invalid pagination cursor")

// logCursor is the log a logs cursor names, "transactionHash:logIndex": the
// last log of a page. The list continues after it in chain order. The cursor
// names no block, so it follows its transaction: after a reorganization it
// is refused unless the transaction holds the log index again.
type logCursor struct {
	tx    common.Hash
	index uint
}

func parseLogCursor(after string) (*logCursor, error) {
	hash, index, ok := strings.Cut(after, ":")
	if !ok {
		return nil, errInvalidListCursor
	}
	tx, err := hexutil.Decode(hash)
	if err != nil || len(tx) != common.HashLength {
		return nil, errInvalidListCursor
	}
	n, err := strconv.ParseUint(index, 10, 32)
	if err != nil {
		return nil, errInvalidListCursor
	}
	return &logCursor{tx: common.BytesToHash(tx), index: uint(n)}, nil
}

// cursorBlock returns the height of the block holding the cursor's
// transaction.
func (s *Schema) cursorBlock(ctx context.Context, c *logCursor) (uint64, error) {
	_, location, err := s.storage.GetTransaction(ctx, c.tx)
	if errors.Is(err, port.ErrNotFound) {
		return 0, errInvalidListCursor
	}
	if err != nil {
		return 0, fmt.Errorf("failed to get the cursor's transaction: %w", s.resolveFailure("failed to get the cursor's transaction", err))
	}
	return location.BlockHeight, nil
}

// rest returns the logs after the cursor's in logs; the cursor's log has to
// be one of them.
func (c *logCursor) rest(logs []map[string]interface{}) ([]map[string]interface{}, error) {
	hash := c.tx.Hex()
	for i, l := range logs {
		if l["transactionHash"] == hash && l["logIndex"] == int(c.index) {
			return logs[i+1:], nil
		}
	}
	return nil, errInvalidListCursor
}

// restOfModels is rest for logs not converted yet.
func (c *logCursor) restOfModels(logs []*model.Log) ([]*model.Log, error) {
	for i, l := range logs {
		if l.TxHash == c.tx && l.Index == c.index {
			return logs[i+1:], nil
		}
	}
	return nil, errInvalidListCursor
}
