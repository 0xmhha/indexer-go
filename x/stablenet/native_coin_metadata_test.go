package stablenet_test

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

// TestProfileDefinesNativeCoinToken: the StableNet profile defines the
// metadata of its NativeCoinAdapter on any StableNet chain id, and nothing
// else; the generic EVM profile defines none.
func TestProfileDefinesNativeCoinToken(t *testing.T) {
	p, ok := chains.Lookup(stablenet.ID)
	require.True(t, ok)
	want := map[common.Address]chains.KnownToken{
		common.HexToAddress("0x0000000000000000000000000000000000001000"): {Name: "WKRC", Symbol: "WKRC", Decimals: 18, NativeView: true},
	}
	for _, chainID := range []uint64{8283, 8282, 7777} {
		require.Equal(t, want, chains.KnownTokensOf(p, chainID), "chain %d", chainID)
	}

	generic, ok := chains.Lookup(evm.ID)
	require.True(t, ok)
	require.Nil(t, chains.KnownTokensOf(generic, 8283))
}
