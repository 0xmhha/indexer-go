package postgres

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
)

// TestExecutionNativeCoinBalanceComesFromTheJournal: in execution mode the
// native coin's entry of GetTokenBalances is the account journal's balance,
// without a balance.native record; an account the journal does not cover has
// no entry.
func TestExecutionNativeCoinBalanceComesFromTheJournal(t *testing.T) {
	s, cfg, addr, a := accountFixture(t)
	ctx := t.Context()
	coin := common.Address{0xc0}
	s.SetNativeCoinContract(coin)
	s.SetKnownTokens(map[common.Address]chains.KnownToken{coin: {Name: "Coin", Symbol: "CN", Decimals: 18, NativeView: true}})
	require.NoError(t, s.SetLatestHeight(ctx, cfg.Anchor.Height))
	states, err := s.FeatureStates(ctx)
	require.NoError(t, err)
	require.Empty(t, states)

	got, err := s.GetTokenBalances(ctx, common.Address(addr), "")
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, coin, got[0].ContractAddress)
	require.Equal(t, "CN", got[0].Symbol)
	require.Equal(t, new(big.Int).SetBytes(a.Balance[:]), got[0].Balance)

	got, err = s.GetTokenBalances(ctx, common.Address{99}, "")
	require.NoError(t, err)
	require.Empty(t, got)

	// A view at 6 decimals truncates the journal's balance.
	s.SetKnownTokens(map[common.Address]chains.KnownToken{coin: {Decimals: 6, NativeView: true}})
	want := new(big.Int).Quo(new(big.Int).SetBytes(a.Balance[:]), big.NewInt(1_000_000_000_000))
	got, err = s.GetTokenBalances(ctx, common.Address(addr), "")
	require.NoError(t, err)
	require.Positive(t, want.Sign())
	require.Len(t, got, 1)
	require.Equal(t, want, got[0].Balance)
}
