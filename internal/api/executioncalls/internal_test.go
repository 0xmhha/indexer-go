package executioncalls

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

type callStore struct {
	enabled bool
	pages   []port.ExecutionCallPage
	err     error
	queries []port.ExecutionCallQuery
}

func (s *callStore) ExecutionSnapshotsEnabled() bool { return s.enabled }

func (s *callStore) ExecutionCalls(_ context.Context, q port.ExecutionCallQuery) (port.ExecutionCallPage, error) {
	s.queries = append(s.queries, q)
	if s.err != nil {
		return port.ExecutionCallPage{}, s.err
	}
	return s.pages[len(s.queries)-1], nil
}

func TestInternalCallsFromTwoPages(t *testing.T) {
	to := execwire.Address{2}
	next := uint32(3)
	ref := execwire.Ref{Height: 5, Hash: execwire.Hash{9}}
	store := &callStore{enabled: true, pages: []port.ExecutionCallPage{
		{Epoch: 7, Ref: ref, Total: 3, Next: &next, Frames: []port.ExecutionCall{
			{CallFrame: execwire.CallFrame{Type: "STATICCALL", To: &to}, Path: []uint32{0}},
			{CallFrame: execwire.CallFrame{Type: "CREATE", Value: &execwire.Word{31: 4}, Error: "out of gas"}, Path: []uint32{1}, Reverted: true},
		}},
		{Epoch: 7, Ref: ref, Total: 3, Frames: []port.ExecutionCall{
			{CallFrame: execwire.CallFrame{Type: "CALL", To: &to, Value: &execwire.Word{}}, Path: []uint32{1, 0}, Reverted: true, AncestorReverted: true},
		}},
	}}
	var admitted []uint32
	calls, err := InternalCalls(t.Context(), store, store, common.Hash{1}, func(n uint32) error {
		admitted = append(admitted, n)
		return nil
	})
	require.NoError(t, err)
	require.Equal(t, []uint32{3}, admitted)
	require.Len(t, store.queries, 2)
	require.Zero(t, store.queries[0].After)
	require.EqualValues(t, 3, store.queries[1].After)
	require.EqualValues(t, 7, store.queries[1].Epoch)
	require.Equal(t, ref.Hash, store.queries[1].Hash)

	require.Len(t, calls, 3)
	for i, call := range calls {
		require.Equal(t, i, call.Index)
		require.EqualValues(t, 5, call.BlockNumber)
	}
	require.Equal(t, []int{1, 1, 2}, []int{calls[0].Depth, calls[1].Depth, calls[2].Depth})
	require.Nil(t, calls[0].Value)
	require.True(t, calls[0].HasTarget)
	require.Equal(t, big.NewInt(4), calls[1].Value)
	require.False(t, calls[1].HasTarget)
	require.Equal(t, common.Address{}, calls[1].To)
	require.Zero(t, calls[2].Value.Sign())
	require.Equal(t, [][2]bool{{false, false}, {true, false}, {true, true}}, [][2]bool{
		{calls[0].Reverted, calls[0].AncestorReverted},
		{calls[1].Reverted, calls[1].AncestorReverted},
		{calls[2].Reverted, calls[2].AncestorReverted},
	})
}

func TestInternalCallsRefusedAfterTheFirstPage(t *testing.T) {
	next := uint32(1)
	store := &callStore{enabled: true, pages: []port.ExecutionCallPage{{Total: 2, Next: &next}}}
	refusal := errors.New("too many")
	_, err := InternalCalls(t.Context(), store, store, common.Hash{1}, func(uint32) error { return refusal })
	require.Equal(t, refusal, err)
	require.Len(t, store.queries, 1)
}

func TestInternalCallsFailures(t *testing.T) {
	tx := common.Hash{1}
	t.Run("not found", func(t *testing.T) {
		store := &callStore{enabled: true, err: port.ErrNotFound}
		calls, err := InternalCalls(t.Context(), store, store, tx, nil)
		require.NoError(t, err)
		require.Empty(t, calls)
		collected, err := InternalCollected(t.Context(), store, tx)
		require.NoError(t, err)
		require.False(t, collected)
	})
	for _, cause := range []error{port.ErrExecutionConflict, execwire.ErrIncomplete, errors.New("boom")} {
		t.Run(cause.Error(), func(t *testing.T) {
			store := &callStore{enabled: true, err: cause}
			_, err := InternalCalls(t.Context(), store, store, tx, nil)
			var marked *port.StoreError
			require.ErrorAs(t, err, &marked)
			require.ErrorIs(t, err, cause)
			collected, err := InternalCollected(t.Context(), store, tx)
			require.ErrorAs(t, err, &marked)
			require.False(t, collected)
		})
	}
	for _, state := range []error{context.Canceled, context.DeadlineExceeded, port.ErrExecutionRewinding, port.ErrExecutionMaintenance, port.ErrExecutionUninitialized} {
		t.Run(state.Error(), func(t *testing.T) {
			store := &callStore{enabled: true, err: state}
			_, err := InternalCalls(t.Context(), store, store, tx, nil)
			require.Equal(t, state, err)
		})
	}
	t.Run("zero hash and disabled policy read nothing", func(t *testing.T) {
		store := &callStore{enabled: true}
		calls, err := InternalCalls(t.Context(), store, store, common.Hash{}, nil)
		require.NoError(t, err)
		require.Empty(t, calls)
		collected, err := InternalCollected(t.Context(), store, common.Hash{})
		require.NoError(t, err)
		require.False(t, collected)

		store.enabled = false
		_, ok := InternalReader(store)
		require.False(t, ok)
		collected, err = InternalCollected(t.Context(), store, tx)
		require.NoError(t, err)
		require.False(t, collected)
		require.Empty(t, store.queries)
	})
}
