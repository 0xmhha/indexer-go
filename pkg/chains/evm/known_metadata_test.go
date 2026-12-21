package evm

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
)

// TestWithKnownTokens: the option answers chains.KnownTokenProfile for the
// chain id asked, with a map the caller may change; without the option the
// profile defines none.
func TestWithKnownTokens(t *testing.T) {
	addr := common.HexToAddress("0x0c")
	defs := map[common.Address]chains.KnownToken{addr: {Name: "Coin", Symbol: "CN", Decimals: 9}}
	p := New("known-tokens-test", WithKnownTokens(func(chainID uint64) map[common.Address]chains.KnownToken {
		if chainID != 1 {
			return nil
		}
		return defs
	}))

	got := chains.KnownTokensOf(p, 1)
	require.Equal(t, defs, got)
	delete(got, addr)
	require.Len(t, defs, 1, "the caller's map is a copy")
	require.Equal(t, defs, chains.KnownTokensOf(p, 1))
	require.Nil(t, chains.KnownTokensOf(p, 2))

	require.Nil(t, chains.KnownTokensOf(New("plain"), 1))
	require.Nil(t, chains.KnownTokensOf(nil, 1))

	require.True(t, chains.DefinesKnownTokens(p))
	require.False(t, chains.DefinesKnownTokens(New("plain")), "without the option the profile defines none")
	require.False(t, chains.DefinesKnownTokens(nil))
}
