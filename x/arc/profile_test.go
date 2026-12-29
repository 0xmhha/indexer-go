package arc_test

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/x/arc"
)

// TestProfileDefinesTheUSDCView: on both Arc chains the ERC-20 USDC contract
// shows the native balance at 6 decimals, and the native coin contract stays
// the system emitter.
func TestProfileDefinesTheUSDCView(t *testing.T) {
	p, ok := chains.Lookup(arc.ID)
	require.True(t, ok)
	want := map[common.Address]chains.KnownToken{
		common.HexToAddress("0x3600000000000000000000000000000000000000"): {Decimals: 6, NativeView: true},
	}
	for _, chainID := range []uint64{5042, 5042002} {
		require.Equal(t, want, chains.KnownTokensOf(p, chainID), "chain %d", chainID)
	}
	emitter, ok := chains.NativeCoinContract(p)
	require.True(t, ok)
	require.Equal(t, arc.NativeEmitter, emitter)
}
