package graphql

import (
	"context"
	"testing"

	gql "github.com/graphql-go/graphql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// cancellingStore ends the request at its first block or receipts read and
// counts those reads. Like the Pebble store, it goes on answering.
type cancellingStore struct {
	*mockStorage
	cancel context.CancelFunc
	reads  int
}

func (s *cancellingStore) GetBlock(context.Context, uint64) (*model.Block, error) {
	s.reads++
	s.cancel()
	return &model.Block{}, nil
}

func (s *cancellingStore) GetBlocks(context.Context, uint64, uint64) ([]*model.Block, error) {
	s.reads++
	s.cancel()
	return []*model.Block{{}}, nil
}

func (s *cancellingStore) GetReceiptsByBlockNumber(context.Context, uint64) ([]*model.Receipt, error) {
	s.reads++
	s.cancel()
	return nil, nil
}

// TestBlockRangeLoopsStopOnAnEndedContext: the resolvers that read block
// after block stop once the request ended.
func TestBlockRangeLoopsStopOnAnEndedContext(t *testing.T) {
	for name, query := range map[string]string{
		"blocks range":        `{ blocksRange(startNumber: "1", endNumber: "50") { count } }`,
		"transactions range":  `{ transactions(filter: {blockNumberFrom: "1", blockNumberTo: "50"}) { totalCount } }`,
		"recent transactions": `{ transactions(filter: {type: 2}) { totalCount } }`,
		"logs range":          `{ logs(filter: {blockNumberFrom: "1", blockNumberTo: "50"}) { totalCount } }`,
		"earliest logs":       `{ logs(filter: {}) { totalCount } }`,
	} {
		store := &cancellingStore{mockStorage: &mockStorage{latestHeight: 100}}
		schema, err := NewSchema(store, zap.NewNop())
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		store.cancel = cancel
		h := &Handler{schema: schema, logger: zap.NewNop()}
		// graphql-go answers when ctx ends; wait for the resolver itself.
		done := make(chan struct{})
		field := schema.schema.QueryType().Fields()
		for _, f := range field {
			if resolve := f.Resolve; resolve != nil {
				f.Resolve = onReturn(resolve, done)
			}
		}
		require.NotEmpty(t, h.Execute(ctx, query, nil).Errors, name)
		<-done
		assert.Equal(t, 1, store.reads, name)
		cancel()
	}
}

// onReturn closes done when the resolver returns.
func onReturn(resolve gql.FieldResolveFn, done chan struct{}) gql.FieldResolveFn {
	return func(p gql.ResolveParams) (interface{}, error) {
		defer close(done)
		return resolve(p)
	}
}
