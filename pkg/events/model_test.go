package events

import (
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// modelBlock converts a block the tests build with go-ethereum to the model
// NewBlockEvent takes. Its hash is the go-ethereum header hash.
func modelBlock(b *types.Block) *model.Block {
	m, err := gethconv.BlockFromGeth(b)
	if err != nil {
		panic(err)
	}
	return m
}
