package ai

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// hanging is a store whose transaction read ends only with its context.
type hanging struct{ *fakeStore }

func (s hanging) GetTransaction(ctx context.Context, _ common.Hash) (*model.Transaction, *port.TxLocation, error) {
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

// A query of the store has its own time limit, shorter than the request's.
func TestEachQueryHasATimeLimit(t *testing.T) {
	f := newFacade(t, hanging{newFake()}, Options{Timeout: time.Minute, QueryTimeout: 20 * time.Millisecond})
	start := time.Now()
	_, err := f.Dossier(context.Background(), TransactionSubject(hashOf(1)), MaxBudget)
	require.ErrorIs(t, err, port.ErrQueryTimeout)
	assert.Less(t, time.Since(start), 10*time.Second)
}

// Without a snapshot a reorganization can leave the receipt of another block
// under a transaction: it is not mixed in.
func TestReceiptOfAnotherBlockIsNotMixedIn(t *testing.T) {
	s := newFake()
	tx := s.send(addr(1), addr(2), 5)
	s.receipts[tx.Hash].BlockHash = hashOf(99)

	of := dossier(t, s, Options{}, TransactionSubject(tx.Hash), MaxBudget)
	require.Len(t, items(of, ItemTransaction), 1)
	assert.Empty(t, items(of, ItemTransaction)[0].Transaction.Status)
	assert.Equal(t, ReasonNotRecorded, section(t, of, SectionTransfers).Reason)

	about := dossier(t, s, Options{}, AddressSubject(addr(1)), MaxBudget)
	require.Len(t, items(about, ItemRecent), 1)
	assert.Empty(t, items(about, ItemRecent)[0].Recent.Status)
}

// emptyStore has indexed no block.
type emptyStore struct{ *fakeStore }

func (s emptyStore) GetLatestHeight(context.Context) (uint64, error) { return 0, port.ErrNotFound }

func TestEmptyStoreAnswersAtHeightZero(t *testing.T) {
	d := dossier(t, emptyStore{newFake()}, Options{}, TransactionSubject(hashOf(1)), MaxBudget)
	assert.Zero(t, d.Height)
	assert.Equal(t, ReasonNotRecorded, section(t, d, SectionTransaction).Reason)
}

// A flow is cut to a size from its deepest edges, and says what was left out.
func TestFlowFitsASize(t *testing.T) {
	s := newFake()
	for i := range 40 {
		s.send(addr(0), addr(1+i), 1)
		s.send(addr(1+i), addr(100+i), 1)
	}
	get := func() *Flow {
		flow, err := newFacade(t, s, Options{}).FundFlow(context.Background(), addr(0), FlowLimits{MaxDepth: 2})
		require.NoError(t, err)
		return flow
	}
	whole := get()
	cut := get()
	require.NoError(t, cut.Fit(8<<10))
	data, err := json.Marshal(cut)
	require.NoError(t, err)
	assert.LessOrEqual(t, len(data), 8<<10)
	assert.True(t, cut.Truncated)
	require.NotEmpty(t, cut.Edges)
	assert.Equal(t, whole.Edges[:len(cut.Edges)], cut.Edges, "the deepest go first")

	reached := map[common.Address]bool{cut.Root: true}
	for _, e := range cut.Edges {
		reached[e.From], reached[e.To] = true, true
	}
	assert.Len(t, cut.Nodes, len(reached), "a node without an edge is dropped")
	last := cut.Left[len(cut.Left)-1]
	assert.Equal(t, OmittedSize, last.Reason)
	assert.Equal(t, len(whole.Edges)-len(cut.Edges), last.Edges)
	assert.Equal(t, len(whole.Nodes)-len(cut.Nodes), last.Nodes)

	again := get()
	require.NoError(t, again.Fit(8<<10))
	assert.Equal(t, cut, again)

	untouched := get()
	require.NoError(t, untouched.Fit(MaxAnswerBytes))
	assert.Equal(t, whole, untouched)
}
