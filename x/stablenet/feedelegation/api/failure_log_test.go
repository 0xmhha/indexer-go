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

// failingHeight answers the latest height with a store failure.
type failingHeight struct{ *storage.PebbleStorage }

func (failingHeight) GetLatestHeight(context.Context) (uint64, error) {
	return 0, &port.StoreError{Cause: errors.New("disk broke")}
}

// TestResolverFailureIsLoggedOnce: a failed read is one log entry with the
// resolver's message and fields, and the client reads what it did before.
func TestResolverFailureIsLoggedOnce(t *testing.T) {
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	core, logs := observer.New(zap.DebugLevel)
	handler, err := graphql.NewHandler(failingHeight{db}, zap.New(core))
	require.NoError(t, err)
	logs.TakeAll()

	result := handler.ExecuteQuery(`{ feeDelegationStats { totalFeeDelegatedTxs } }`, nil)

	require.Len(t, result.Errors, 1)
	assert.Equal(t, publicerror.Internal, result.Errors[0].Message)
	entries := logs.FilterLevelExact(zap.ErrorLevel).All()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	assert.Equal(t, "failed to get fee delegation stats", fields["failure"])
	assert.Contains(t, fields, "fromBlock")
	assert.Contains(t, fields["error"], "disk broke")
}
