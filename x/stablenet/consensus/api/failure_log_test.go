package api

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// failingKV answers every key read with a store failure.
type failingKV struct{ *storage.PebbleStorage }

func (failingKV) Get(context.Context, []byte) ([]byte, error) {
	return nil, &port.StoreError{Cause: errors.New("disk broke")}
}

// TestResolverFailureIsLoggedOnce: a failed read is one log entry with the
// resolver's message and fields, and the client reads what it did before.
func TestResolverFailureIsLoggedOnce(t *testing.T) {
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	core, logs := observer.New(zap.DebugLevel)
	handler, err := graphql.NewHandler(failingKV{db}, zap.New(core))
	require.NoError(t, err)
	logs.TakeAll()

	result := handler.ExecuteQuery(`{ wbftBlockExtra(blockNumber: "1") { blockNumber } }`, nil)

	require.Len(t, result.Errors, 1)
	assert.Equal(t, publicerror.Internal, result.Errors[0].Message)
	entries := logs.FilterLevelExact(zap.ErrorLevel).All()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	assert.Equal(t, "failed to get WBFT block extra", fields["failure"])
	assert.Contains(t, fields, "blockNumber")
	assert.Contains(t, fields["error"], "disk broke")
}
