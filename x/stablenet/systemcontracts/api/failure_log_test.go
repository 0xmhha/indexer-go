package api

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// failingSupply answers the total supply with a store failure.
type failingSupply struct{ *richMock }

func (failingSupply) GetTotalSupply(context.Context) (*big.Int, error) {
	return nil, &port.StoreError{Cause: errors.New("disk broke")}
}

// TestResolverFailureIsLoggedOnce: a failed read is one log entry with the
// resolver's message, and the client reads what it did before.
func TestResolverFailureIsLoggedOnce(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	handler, err := graphql.NewHandler(failingSupply{&richMock{}}, zap.New(core))
	require.NoError(t, err)
	logs.TakeAll()

	result := handler.ExecuteQuery(`{ totalSupply }`, nil)

	require.Len(t, result.Errors, 1)
	assert.Equal(t, publicerror.Internal, result.Errors[0].Message)
	entries := logs.FilterLevelExact(zap.ErrorLevel).All()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	assert.Equal(t, "failed to get total supply", fields["failure"])
	assert.Contains(t, fields["error"], "disk broke")
}
