package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// rangeLogStore answers GetLogs with perBlock logs for every block of the
// requested range, and records each call's range.
//
// It follows the port contract: a ToBlock of 0 is open-ended and means the
// latest indexed height (port.LogFilter). fixedRows, when set, makes every call
// return that many rows whatever the range (a store that ignores the range).
type rangeLogStore struct {
	*mockStorage
	perBlock  int
	fixedRows int
	logs      []*model.Log // when set, returned for every call
	calls     [][2]uint64
}

func (s *rangeLogStore) GetLogs(_ context.Context, f *port.LogFilter) ([]*model.Log, error) {
	s.calls = append(s.calls, [2]uint64{f.FromBlock, f.ToBlock})
	if s.logs != nil {
		return s.logs, nil
	}
	if s.fixedRows > 0 {
		return make([]*model.Log, s.fixedRows), nil
	}
	to := f.ToBlock
	if to == 0 {
		to = s.latestHeight
	}
	var logs []*model.Log
	for n := f.FromBlock; n <= to; n++ {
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

// logQuery sends one eth_getLogs request with the given raw filter object.
func logQuery(s *Server, filter string) (interface{}, *Error) {
	return s.HandleMethodDirect(context.Background(), "eth_getLogs", json.RawMessage(`[`+filter+`]`))
}

// TestGetLogsOpenEndedToBlockIsBounded: a toBlock of 0 means "up to latest" to
// the stores, so it must be bounded as the latest height, not as block 0.
func TestGetLogsOpenEndedToBlockIsBounded(t *testing.T) {
	for name, filter := range map[string]string{
		"toBlock 0x0":          `{"fromBlock":"0x1","toBlock":"0x0"}`,
		"toBlock earliest":     `{"fromBlock":"0x1","toBlock":"earliest"}`,
		"from 0 to 0":          `{"fromBlock":"0x0","toBlock":"0x0"}`,
		"from earliest to 0":   `{"fromBlock":"earliest","toBlock":"earliest"}`,
		"decimal toBlock zero": `{"fromBlock":1,"toBlock":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, store := newLogLimitServer(1)
			defer s.Close()
			_, err := logQuery(s, filter)
			require.NotNil(t, err)
			assert.Equal(t, LimitExceeded, err.Code)
			assert.Empty(t, store.calls, "nothing was read for a range over the cap")
		})
	}
}

// TestGetLogsGenesisBlockHashReturnsNothing: the genesis block has no logs, and
// the stores read a block number of 0 as "up to latest", so the request is
// answered without reading them.
func TestGetLogsGenesisBlockHashReturnsNothing(t *testing.T) {
	s, store := newLogLimitServer(1)
	defer s.Close()
	genesis := types.NewBlockWithHeader(&types.Header{Number: big.NewInt(0)})
	store.blocksByHash = map[common.Hash]*types.Block{genesis.Hash(): genesis}
	res, err := logQuery(s, `{"blockHash":"`+genesis.Hash().Hex()+`"}`)
	require.Nil(t, err)
	assert.Empty(t, res)
	assert.Empty(t, store.calls)
}

// TestGetLogsBlockHashKeepsOnlyThatBlock: whatever the store returns for the
// block's number, only logs of the requested hash are answered.
func TestGetLogsBlockHashKeepsOnlyThatBlock(t *testing.T) {
	s, store := newLogLimitServer(0)
	defer s.Close()
	block := types.NewBlockWithHeader(&types.Header{Number: big.NewInt(7)})
	store.blocksByHash = map[common.Hash]*types.Block{block.Hash(): block}
	store.logs = []*model.Log{
		{BlockNumber: 7, BlockHash: block.Hash(), Index: 0},
		{BlockNumber: 7, BlockHash: common.Hash{0xaa}, Index: 1}, // a fork's block of the same height
		{BlockNumber: 6, BlockHash: common.Hash{0xbb}, Index: 2},
	}
	res, err := logQuery(s, `{"blockHash":"`+block.Hash().Hex()+`"}`)
	require.Nil(t, err)
	got := res.([]interface{})
	require.Len(t, got, 1)
	assert.Equal(t, "0x0", got[0].(map[string]interface{})["logIndex"])
}

// TestGetLogsInvertedRangeIsAnError: from after to is refused as go-ethereum
// refuses it (-32000, "invalid block range params"), without reading the stores.
func TestGetLogsInvertedRangeIsAnError(t *testing.T) {
	for name, filter := range map[string]string{
		"from after to":                `{"fromBlock":"0x20","toBlock":"0x10"}`,
		"from above latest, to latest": `{"fromBlock":"0xc351","toBlock":"0x0"}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, store := newLogLimitServer(1)
			defer s.Close()
			_, err := logQuery(s, filter)
			require.NotNil(t, err)
			assert.Equal(t, InvalidBlockRange, err.Code)
			assert.Equal(t, "invalid block range params", err.Message)
			assert.Empty(t, store.calls)
		})
	}
}

// TestNewFilterInvertedRangeIsAnError: eth_newFilter refuses an explicit inverted range too.
func TestNewFilterInvertedRangeIsAnError(t *testing.T) {
	s, _ := newLogLimitServer(1)
	defer s.Close()
	_, err := s.HandleMethodDirect(context.Background(), "eth_newFilter", json.RawMessage(`[{"fromBlock":"0x20","toBlock":"0x10"}]`))
	require.NotNil(t, err)
	assert.Equal(t, InvalidBlockRange, err.Code)
	assert.Equal(t, 0, s.handler.filterManager.FilterCount())
}

// TestGetLogsEmptyChainReadsNothing: with no indexed block the latest height is 0
// and an open range would turn into a read of everything.
func TestGetLogsEmptyChainReadsNothing(t *testing.T) {
	s, store := newLogLimitServer(1)
	defer s.Close()
	store.latestHeight = 0
	res, err := logQuery(s, `{"fromBlock":"0x0","toBlock":"latest"}`)
	require.Nil(t, err)
	assert.Empty(t, res)
	assert.Empty(t, store.calls)
}

func TestGetFilterLogsOpenEndedToBlockIsBounded(t *testing.T) {
	for name, filter := range map[string]string{
		"toBlock 0x0":      `{"fromBlock":"0x1","toBlock":"0x0"}`,
		"toBlock earliest": `{"fromBlock":"0x1","toBlock":"earliest"}`,
		"from 0 to 0":      `{"fromBlock":"0x0","toBlock":"0x0"}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, store := newLogLimitServer(1)
			defer s.Close()
			id, err := s.HandleMethodDirect(context.Background(), "eth_newFilter", json.RawMessage(`[`+filter+`]`))
			require.Nil(t, err)
			_, err = s.HandleMethodDirect(context.Background(), "eth_getFilterLogs", json.RawMessage(`["`+id.(string)+`"]`))
			require.NotNil(t, err)
			assert.Equal(t, LimitExceeded, err.Code)
			assert.Empty(t, store.calls)
		})
	}
}

// TestGetLogsOversizedFilterWinsOverBlockHashShortcuts: an oversized filter is
// refused with InvalidParams whatever the blockHash is (the genesis block, an
// unknown block, a stored block), before the store is read.
func TestGetLogsOversizedFilterWinsOverBlockHashShortcuts(t *testing.T) {
	s, store := newLogLimitServer(1)
	defer s.Close()
	genesis := types.NewBlockWithHeader(&types.Header{Number: big.NewInt(0)})
	block := types.NewBlockWithHeader(&types.Header{Number: big.NewInt(7)})
	store.blocksByHash = map[common.Hash]*types.Block{genesis.Hash(): genesis, block.Hash(): block}
	oversized := `"address":` + addressList(maxLogFilterAddresses+1)

	for name, hash := range map[string]common.Hash{
		"genesis": genesis.Hash(), "stored": block.Hash(), "unknown": {0xee},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := logQuery(s, `{"blockHash":"`+hash.Hex()+`",`+oversized+`}`)
			require.NotNil(t, err)
			assert.Equal(t, InvalidParams, err.Code)
			assert.Empty(t, store.calls)
		})
	}
}
