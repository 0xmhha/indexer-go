package jsonrpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The indexer has no pending transaction source: a pending transaction filter
// can be created and polled, and every poll is an empty list.
func TestPendingTransactionFilterReturnsEmptyList(t *testing.T) {
	s, _ := newLogLimitServer(0)
	t.Cleanup(s.Close)
	ctx := context.Background()

	id, rpcErr := newFilterVia(s, ctx, "eth_newPendingTransactionFilter", `[]`)
	require.Nil(t, rpcErr)

	for i := 0; i < 2; i++ {
		res, rpcErr := s.HandleMethodDirect(ctx, "eth_getFilterChanges", json.RawMessage(`["`+id+`"]`))
		require.Nil(t, rpcErr)
		hashes, ok := res.([]string)
		require.True(t, ok, "result type %T", res)
		assert.NotNil(t, hashes)
		assert.Empty(t, hashes)
	}
}
