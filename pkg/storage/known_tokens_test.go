package storage

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestKnownTokenMetadataApplies: a token the chain profile defines
// (SetKnownTokens) gets that metadata without a stored or fetched one, and
// only in the store it was given to.
func TestKnownTokenMetadataApplies(t *testing.T) {
	addr := common.HexToAddress("0x00000000000000000000000000000000000c0de1")

	s := newTestPebble(t)
	s.SetKnownTokens(map[common.Address]chains.KnownToken{addr: {Name: "Coin", Symbol: "CN", Decimals: 18}})
	tb := &port.TokenBalance{}
	s.applyTokenMetadata(context.Background(), tb, addr)
	require.Equal(t, "Coin", tb.Name)
	require.Equal(t, "CN", tb.Symbol)
	require.NotNil(t, tb.Decimals)
	require.Equal(t, 18, *tb.Decimals)

	other := newTestPebble(t)
	tb = &port.TokenBalance{}
	other.applyTokenMetadata(context.Background(), tb, addr)
	require.Empty(t, tb.Name, "another store does not see the definition")
	require.Nil(t, tb.Decimals)
}
