package graphql

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func TestParseLogCursor(t *testing.T) {
	hash := "0x" + strings.Repeat("ab", common.HashLength)
	for _, c := range []struct {
		name, after string
		ok          bool
	}{
		{"hash and index", hash + ":7", true},
		{"largest index", hash + ":4294967295", true},
		{"index over 32 bits", hash + ":4294967296", false},
		{"hash of 33 bytes", hash + "ab:7", false},
		{"hash of 31 bytes", hash[:len(hash)-2] + ":7", false},
		{"no index", hash, false},
	} {
		_, err := parseLogCursor(c.after)
		if c.ok {
			assert.NoError(t, err, c.name)
		} else {
			assert.ErrorIs(t, err, errInvalidListCursor, c.name)
		}
	}
}

// TestLogCursorNamesItsTransaction: a log of another transaction with the
// same index is not the cursor's.
func TestLogCursorNamesItsTransaction(t *testing.T) {
	logs := []*model.Log{{TxHash: common.Hash{1}}, {TxHash: common.Hash{2}}, {TxHash: common.Hash{3}}}
	rest, err := (&logCursor{tx: common.Hash{2}}).restOfModels(logs)
	require.NoError(t, err)
	assert.Equal(t, logs[2:], rest)
	_, err = (&logCursor{tx: common.Hash{4}}).restOfModels(logs)
	assert.ErrorIs(t, err, errInvalidListCursor)
}

type cursorStore struct {
	port.QueryStore
	err error
}

func (s cursorStore) GetTransaction(context.Context, common.Hash) (*model.Transaction, *port.TxLocation, error) {
	return nil, nil, s.err
}

// TestLogCursorStoreFailure: only an unknown transaction makes the cursor
// invalid; a failure of the store stays one.
func TestLogCursorStoreFailure(t *testing.T) {
	block := func(err error) error {
		s := &Schema{storage: cursorStore{err: err}, logger: zap.NewNop()}
		_, got := s.cursorBlock(context.Background(), &logCursor{})
		return got
	}
	assert.ErrorIs(t, block(port.ErrNotFound), errInvalidListCursor)
	failure := errors.New("disk")
	got := block(failure)
	assert.ErrorIs(t, got, failure)
	assert.NotErrorIs(t, got, errInvalidListCursor)
}
