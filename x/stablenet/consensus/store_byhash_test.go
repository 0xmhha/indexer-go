package consensus

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// relationalBackend has the shape of the PostgreSQL store: blocks are found
// by hash through the block reader and the key-value space holds no Pebble
// hash index.
type relationalBackend struct {
	port.KV
	port.BlockReader
	blocks map[common.Hash]*model.Block
	kv     map[string][]byte
}

func (b *relationalBackend) Get(_ context.Context, key []byte) ([]byte, error) {
	if v, ok := b.kv[string(key)]; ok {
		return v, nil
	}
	return nil, port.ErrNotFound
}

func (b *relationalBackend) GetBlockByHash(_ context.Context, h common.Hash) (*model.Block, error) {
	if blk, ok := b.blocks[h]; ok {
		return blk, nil
	}
	return nil, port.ErrNotFound
}

func (b *relationalBackend) GetLatestHeight(context.Context) (uint64, error) {
	return 0, port.ErrNotFound
}

func TestGetWBFTBlockExtraByHashUsesBlockReader(t *testing.T) {
	hash := common.HexToHash("0xabc")
	extraJSON, err := json.Marshal(&WBFTBlockExtra{BlockNumber: 42, BlockHash: hash, Round: 3})
	require.NoError(t, err)
	backend := &relationalBackend{
		blocks: map[common.Hash]*model.Block{hash: {Number: 42, Hash: hash}},
		kv:     map[string][]byte{string(WBFTBlockExtraKey(42)): extraJSON},
	}

	got, err := NewStore(backend, nil).GetWBFTBlockExtraByHash(context.Background(), hash)
	require.NoError(t, err)
	require.Equal(t, uint64(42), got.BlockNumber)
	require.Equal(t, uint32(3), uint32(got.Round))
}

func TestGetWBFTBlockExtraByHashUnknownHash(t *testing.T) {
	backend := &relationalBackend{blocks: map[common.Hash]*model.Block{}, kv: map[string][]byte{}}
	_, err := NewStore(backend, nil).GetWBFTBlockExtraByHash(context.Background(), common.HexToHash("0xdead"))
	require.True(t, errors.Is(err, port.ErrNotFound), "got %v", err)
}
