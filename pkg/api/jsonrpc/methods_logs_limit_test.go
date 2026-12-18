package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// rangeLogStore answers GetLogs with perBlock logs for every block of the
// requested range, and records each call's range.
type rangeLogStore struct {
	*mockStorage
	perBlock int
	calls    [][2]uint64
}

func (s *rangeLogStore) GetLogs(_ context.Context, f *port.LogFilter) ([]*model.Log, error) {
	s.calls = append(s.calls, [2]uint64{f.FromBlock, f.ToBlock})
	var logs []*model.Log
	for n := f.FromBlock; n <= f.ToBlock; n++ {
		for i := 0; i < s.perBlock; i++ {
			logs = append(logs, &model.Log{BlockNumber: n, Index: uint(i), Address: common.Address{1}})
		}
	}
	return logs, nil
}

func newLogLimitServer(perBlock int) (*Server, *rangeLogStore) {
	store := &rangeLogStore{mockStorage: &mockStorage{latestHeight: 50000}, perBlock: perBlock}
	return NewServer(store, zap.NewNop()), store
}

func getLogs(t *testing.T, s *Server, from, to string) ([]interface{}, *Error) {
	t.Helper()
	res, err := s.HandleMethodDirect(context.Background(), "eth_getLogs",
		json.RawMessage(`[{"fromBlock":"`+from+`","toBlock":"`+to+`"}]`))
	if err != nil {
		return nil, err
	}
	return res.([]interface{}), nil
}

func TestGetLogsRejectsRangeOverLimit(t *testing.T) {
	s, store := newLogLimitServer(0)
	defer s.Close()
	_, err := getLogs(t, s, "0x0", "0x4e20") // 0..20000
	require.NotNil(t, err)
	assert.Equal(t, LimitExceeded, err.Code)
	assert.Contains(t, err.Message, "max block range")
	assert.Empty(t, store.calls, "the store is not read for a range over the limit")

	// Omitted bounds mean genesis..latest, which is over the limit here.
	res, err := s.HandleMethodDirect(context.Background(), "eth_getLogs", json.RawMessage(`[{}]`))
	require.Nil(t, res)
	require.NotNil(t, err)
	assert.Equal(t, LimitExceeded, err.Code)

	// Exactly the limit is served.
	_, err = getLogs(t, s, "0x0", "0x270f") // 0..9999
	require.Nil(t, err)
}

func TestGetLogsRejectsRowsOverLimit(t *testing.T) {
	s, store := newLogLimitServer(1500) // 1500 rows per block
	defer s.Close()
	_, err := getLogs(t, s, "0x1", "0x2710") // 10000 blocks
	require.NotNil(t, err)
	assert.Equal(t, LimitExceeded, err.Code)
	assert.Contains(t, err.Message, "more than")
	assert.Less(t, len(store.calls), 10, "reading stops once the rows are over the limit")
}

func TestGetLogsChunkedResultEqualsSingleCall(t *testing.T) {
	s, store := newLogLimitServer(1)
	defer s.Close()
	got, err := getLogs(t, s, "0x64", "0x1387") // blocks 100..4999, one log each
	require.Nil(t, err)

	// The result is what one read of the whole range returns: every block
	// once, ascending.
	require.Len(t, got, 4900)
	for i, l := range got {
		assert.Equal(t, fmt.Sprintf("0x%x", 100+i), l.(map[string]interface{})["blockNumber"], "log %d", i)
	}

	// The reads cover the range once, in order, in pieces of at most 1000 blocks.
	require.Greater(t, len(store.calls), 1, "the range was read in more than one piece")
	next := uint64(100)
	for _, c := range store.calls {
		assert.Equal(t, next, c[0])
		assert.LessOrEqual(t, c[1]-c[0]+1, uint64(1000))
		next = c[1] + 1
	}
	assert.Equal(t, uint64(5000), next)
}

func TestGetFilterLogsAppliesSameLimits(t *testing.T) {
	s, _ := newLogLimitServer(0)
	defer s.Close()
	id, err := s.HandleMethodDirect(context.Background(), "eth_newFilter",
		json.RawMessage(`[{"fromBlock":"0x0","toBlock":"0x4e20"}]`))
	require.Nil(t, err)
	_, err = s.HandleMethodDirect(context.Background(), "eth_getFilterLogs", json.RawMessage(`["`+id.(string)+`"]`))
	require.NotNil(t, err)
	assert.Equal(t, LimitExceeded, err.Code)
}
