package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func newTestFilterManager(t *testing.T) *FilterManager {
	t.Helper()
	fm := NewFilterManager(context.Background(), time.Minute)
	t.Cleanup(fm.Close)
	t.Cleanup(fm.Close)
	return fm
}

func TestFilterIDsDoNotCollideBeyond256(t *testing.T) {
	fm := newTestFilterManager(t)
	fm.SetMaxFiltersPerClient(maxFilters) // one bucket holds them all here
	ids := map[string]bool{}
	for i := 0; i < 1000; i++ {
		ids[mustNewFilter(t, fm, BlockFilterType, nil, 0, false)] = true
	}
	require.Equal(t, 1000, len(ids), "every filter has its own ID")
	assert.Equal(t, 1000, fm.FilterCount(), "none overwrote another")
	for id := range ids {
		_, ok := fm.GetFilter(id)
		require.True(t, ok, id)
	}
}

func TestFilterIDHas128BitsOfEntropy(t *testing.T) {
	fm := newTestFilterManager(t)
	a := mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
	b := mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
	for _, id := range []string{a, b} {
		require.Len(t, id, 34, "0x and 32 hex digits")
		assert.Equal(t, "0x", id[:2])
	}
	assert.NotEqual(t, a, b)
	// A counter would differ from the previous ID only in the last digits.
	assert.NotEqual(t, a[:30], b[:30], "IDs are not sequential")
}

func TestFilterIDRandFailureReturnsError(t *testing.T) {
	fm := newTestFilterManager(t)
	boom := errors.New("no entropy")
	fm.randRead = func([]byte) (int, error) { return 0, boom }
	id, err := fm.NewFilter(LogFilterType, &port.LogFilter{}, 0, false)
	require.ErrorIs(t, err, boom)
	assert.Empty(t, id)
	assert.Zero(t, fm.FilterCount(), "no filter was created")
}

func TestFilterIDCollisionRetriesOnce(t *testing.T) {
	fm := newTestFilterManager(t)
	calls := 0
	fm.randRead = func(b []byte) (int, error) {
		calls++
		// Calls 1 and 2 give the same ID (the second collides); the retry differs.
		for i := range b {
			b[i] = 1
		}
		if calls == 3 {
			b[0] = 2
		}
		return len(b), nil
	}
	first := mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
	second := mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
	assert.NotEqual(t, first, second)
	assert.Equal(t, 2, fm.FilterCount())

	fm.randRead = func(b []byte) (int, error) { // always the same: the retry collides too
		for i := range b {
			b[i] = 1
		}
		return len(b), nil
	}
	_, err := fm.NewFilter(BlockFilterType, nil, 0, false)
	require.Error(t, err)
	assert.Equal(t, 2, fm.FilterCount(), "an existing filter is not overwritten")
}

func TestFilterCapRejectsExcess(t *testing.T) {
	fm := newTestFilterManager(t)
	fm.SetMaxFiltersPerClient(maxFilters) // the global cap, not the per-client one
	var first string
	for i := 0; i < maxFilters; i++ {
		id := mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
		if i == 0 {
			first = id
		}
	}
	_, err := fm.NewFilter(BlockFilterType, nil, 0, false)
	require.ErrorIs(t, err, ErrTooManyFilters)
	assert.Equal(t, maxFilters, fm.FilterCount())

	// Uninstalling one makes room again; the others are untouched.
	require.True(t, fm.RemoveFilter(first))
	_ = mustNewFilter(t, fm, BlockFilterType, nil, 0, false)
	assert.Equal(t, maxFilters, fm.FilterCount())
}

func TestEthNewFilterAtCapReturnsLimitExceeded(t *testing.T) {
	s, _ := newLogLimitServer(0)
	defer s.Close()
	// Fill the global cap from many clients, each below the default
	// per-client cap, so that only the global check can refuse the next one.
	perClient := s.handler.filterManager.MaxFiltersPerClient()
	require.Less(t, perClient, maxFilters)
	for i := 0; i < maxFilters; i++ {
		client := fmt.Sprintf("client-%d", i/perClient)
		_, err := s.handler.filterManager.NewFilterForClient(client, BlockFilterType, nil, 0, false)
		require.NoError(t, err)
	}
	fresh := clientCtx("192.0.2.200") // holds no filter yet
	for _, method := range []string{"eth_newFilter", "eth_newBlockFilter", "eth_newPendingTransactionFilter"} {
		params := json.RawMessage(`[]`)
		if method == "eth_newFilter" {
			params = json.RawMessage(`[{}]`)
		}
		_, err := s.HandleMethodDirect(fresh, method, params)
		require.NotNil(t, err, method)
		assert.Equal(t, LimitExceeded, err.Code, method)
		assert.Contains(t, err.Message, "too many active filters", method)
		assert.NotContains(t, err.Message, "per client", method, "the global cap refused, not the client's")
	}
}
