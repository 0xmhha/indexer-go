package graphql

import (
	"context"
	"errors"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// failingExtensionError is what extensionFailure answers.
type failingExtensionError struct{}

func init() {
	RegisterExtension("zz.failure", func(e *Extension) {
		e.AddQuery("extensionFailure", &graphql.Field{
			Type: graphql.String,
			Resolve: func(p graphql.ResolveParams) (interface{}, error) {
				err, ok := p.Context.Value(failingExtensionError{}).(error)
				if !ok {
					return nil, nil
				}
				return nil, e.Failure("failed to read the extension", err, zap.String("key", "value"))
			},
		})
	})
}

// TestExtensionFailureIsLoggedOnce: a failure an extension returns is one log
// entry with its message and fields, and the client reads no cause.
func TestExtensionFailureIsLoggedOnce(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	handler, err := NewHandler(&mockStorage{}, zap.New(core))
	require.NoError(t, err)
	logs.TakeAll()

	ctx := context.WithValue(t.Context(), failingExtensionError{}, error(&port.StoreError{Cause: errors.New("disk broke")}))
	result := handler.Execute(ctx, `{ extensionFailure }`, nil)

	require.Len(t, result.Errors, 1)
	assert.Equal(t, publicerror.Internal, result.Errors[0].Message)
	entries := logs.FilterLevelExact(zap.ErrorLevel).All()
	require.Len(t, entries, 1)
	fields := entries[0].ContextMap()
	assert.Equal(t, "failed to read the extension", fields["failure"])
	assert.Equal(t, "value", fields["key"])
	assert.Contains(t, fields["error"], "disk broke")
}
