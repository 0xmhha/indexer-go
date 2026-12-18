package stablenet

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/0xmhha/indexer-go/pkg/chains/capabilities/wbft"
)

// extraLayout is StableNet's WBFT extra-data layout: [vanity, randaoReveal,
// prevRound, prevPreparedSeal, prevCommittedSeal, round, preparedSeal,
// committedSeal, gasTip, epochInfo].
const extraLayout = wbft.StableNet

// HeaderHash computes a StableNet block hash. WBFT blocks (difficulty 1) hash
// the header with the current round's seals removed and the round set to 0,
// so the hash identifies the block independently of who signed it and in
// which round. Other headers use the plain Ethereum rule.
func HeaderHash(h *types.Header) common.Hash {
	return wbft.HeaderHash(h, extraLayout)
}
