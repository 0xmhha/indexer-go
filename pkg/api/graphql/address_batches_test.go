package graphql

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// batchFaultStorage holds one transaction per block 1, 3, 5, 7 and 9, with
// faults injected per block height. It has no port.BlockTimeReader.
type batchFaultStorage struct {
	*mockStorage
	txErr, blockErr map[uint64]error
	batchErr        error // fails GetTransactions as a whole

	singleTxs, singleBlocks int
}

func faultTxHash(h uint64) common.Hash { return common.BigToHash(new(big.Int).SetUint64(h)) }

func (s *batchFaultStorage) GetTransactionsByAddress(context.Context, common.Address, port.Page) ([]common.Hash, string, error) {
	var out []common.Hash
	for h := uint64(1); h <= 9; h += 2 {
		out = append(out, faultTxHash(h))
	}
	return out, "", nil
}

func (s *batchFaultStorage) tx(h uint64) (*model.Transaction, *port.TxLocation, error) {
	if err := s.txErr[h]; err != nil {
		return nil, nil, err
	}
	return &model.Transaction{Hash: faultTxHash(h), Value: new(big.Int)}, &port.TxLocation{BlockHeight: h}, nil
}

func (s *batchFaultStorage) GetTransaction(_ context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, error) {
	s.singleTxs++
	return s.tx(hash.Big().Uint64())
}

func (s *batchFaultStorage) GetTransactions(_ context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	txs, locations := make([]*model.Transaction, len(hashes)), make([]*port.TxLocation, len(hashes))
	if s.batchErr != nil {
		return txs, locations, s.batchErr
	}
	var first error
	for i, hash := range hashes {
		tx, location, err := s.tx(hash.Big().Uint64())
		if first == nil {
			first = err
		}
		txs[i], locations[i] = tx, location
	}
	return txs, locations, first
}

func (s *batchFaultStorage) GetBlock(_ context.Context, h uint64) (*model.Block, error) {
	s.singleBlocks++
	if err := s.blockErr[h]; err != nil {
		return nil, err
	}
	return &model.Block{Number: h, Time: 1000 + h}, nil
}

// blockTimeStorage is batchFaultStorage with port.BlockTimeReader.
type blockTimeStorage struct {
	*batchFaultStorage
	timesErr error
}

func (s *blockTimeStorage) GetBlockTimes(_ context.Context, heights []uint64) (map[uint64]uint64, error) {
	if s.timesErr != nil {
		return nil, s.timesErr
	}
	out := make(map[uint64]uint64, len(heights))
	for _, h := range heights {
		out[h] = 1000 + h
	}
	return out, nil
}

// timestamps queries the address's transactions and returns the block time
// of each node, "" for a node without one.
func timestamps(t *testing.T, s port.QueryStore) []string {
	t.Helper()
	handler, err := NewHandler(s, zap.NewNop())
	require.NoError(t, err)
	res := handler.ExecuteQuery(`{ transactionsByAddress(address: "0x0000000000000000000000000000000000000001") { nodes { blockTimestamp } totalCount } }`, nil)
	require.Empty(t, res.Errors)
	connection := res.Data.(map[string]interface{})["transactionsByAddress"].(map[string]interface{})
	out := []string{}
	for _, node := range connection["nodes"].([]interface{}) {
		ts, _ := node.(map[string]interface{})["blockTimestamp"].(string)
		out = append(out, ts)
	}
	assert.EqualValues(t, len(out), connection["totalCount"])
	return out
}

func TestTransactionsByAddressBatchFaults(t *testing.T) {
	broken := errors.New("record does not decode")
	lost := &port.StoreError{Cause: errors.New("connection lost")}
	all := []string{"1001", "1003", "1005", "1007", "1009"}
	newStore := func() *batchFaultStorage { return &batchFaultStorage{mockStorage: &mockStorage{}} }

	t.Run("an unreadable or missing transaction is left out", func(t *testing.T) {
		s := newStore()
		s.txErr = map[uint64]error{3: port.ErrNotFound, 7: broken}
		assert.Equal(t, []string{"1001", "1005", "1009"}, timestamps(t, s))
		assert.Equal(t, 2, s.singleTxs, "only those left out of the batch are read alone")
	})

	t.Run("an unreadable block costs only its own time", func(t *testing.T) {
		s := newStore()
		s.blockErr = map[uint64]error{5: broken}
		assert.Equal(t, []string{"1001", "1003", "", "1007", "1009"}, timestamps(t, s))
	})

	t.Run("a failed batch does not change the answer", func(t *testing.T) {
		s := newStore()
		s.batchErr = lost
		assert.Equal(t, all, timestamps(t, s))
		assert.Equal(t, 5, s.singleTxs)
	})

	t.Run("block times are read at once", func(t *testing.T) {
		s := &blockTimeStorage{batchFaultStorage: newStore()}
		assert.Equal(t, all, timestamps(t, s))
		assert.Zero(t, s.singleBlocks)
	})

	t.Run("failed block times are read block by block", func(t *testing.T) {
		s := &blockTimeStorage{batchFaultStorage: newStore(), timesErr: lost}
		assert.Equal(t, all, timestamps(t, s))
		assert.Equal(t, 5, s.singleBlocks)
	})
}
