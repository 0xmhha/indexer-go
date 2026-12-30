package porttest

import (
	"context"
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Token contracts of the token fixtures.
var (
	tokensERC20a  = common.HexToAddress("0x0000000000000000000000000000000000002001")
	tokensERC20b  = common.HexToAddress("0x0000000000000000000000000000000000002002")
	tokensERC721  = common.HexToAddress("0x0000000000000000000000000000000000007201")
	tokensERC1155 = common.HexToAddress("0x0000000000000000000000000000000000011551")
	tokensUnknown = common.HexToAddress("0x0000000000000000000000000000000000000bad")
)

// tokensMetadata returns token metadata for addr.
func tokensMetadata(addr common.Address, std port.TokenStandard, name, symbol string) *port.TokenMetadata {
	m := &port.TokenMetadata{
		Address: addr, Standard: std, Name: name, Symbol: symbol,
		DetectedAt: 7, CreatedAt: time.Unix(int64(baseTime), 123).UTC(), UpdatedAt: time.Unix(int64(baseTime)+60, 456).UTC(),
		SupportsERC165: std != port.TokenStandardERC20, SupportsMetadata: true,
	}
	if std == port.TokenStandardERC20 {
		m.Decimals = 18
		m.TotalSupply, _ = new(big.Int).SetString("1000000000000000000000000", 10)
	} else {
		m.BaseURI = "ipfs://base/"
		m.SupportsEnumerable = std == port.TokenStandardERC721
	}
	return m
}

// tokensMetadataSet returns the metadata fixture: two ERC-20 tokens, one
// ERC-721 and one ERC-1155.
func tokensMetadataSet() []*port.TokenMetadata {
	return []*port.TokenMetadata{
		tokensMetadata(tokensERC20a, port.TokenStandardERC20, "Stable Coin", "USDX"),
		tokensMetadata(tokensERC20b, port.TokenStandardERC20, "Wrapped Ether", "WETH"),
		tokensMetadata(tokensERC721, port.TokenStandardERC721, "Punks", "PUNK"),
		tokensMetadata(tokensERC1155, port.TokenStandardERC1155, "Items", "ITEM"),
	}
}

// tokensSaveAll stores metadata through the port.
func tokensSaveAll(t *testing.T, s tokenMetadataStore, ms []*port.TokenMetadata) {
	t.Helper()
	for _, m := range ms {
		require.NoError(t, s.SaveTokenMetadata(context.Background(), m))
	}
}

// tokensAddresses returns the addresses of metadata records.
func tokensAddresses(ms []*port.TokenMetadata) []common.Address {
	out := make([]common.Address, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Address)
	}
	return out
}

// assertTokenMetadata compares two metadata records.
func assertTokenMetadata(t *testing.T, want, got *port.TokenMetadata) {
	t.Helper()
	require.NotNil(t, got)
	assert.True(t, want.CreatedAt.Equal(got.CreatedAt), "createdAt %v != %v", want.CreatedAt, got.CreatedAt)
	assert.True(t, want.UpdatedAt.Equal(got.UpdatedAt), "updatedAt %v != %v", want.UpdatedAt, got.UpdatedAt)
	if want.TotalSupply == nil {
		assert.Nil(t, got.TotalSupply)
	} else {
		require.NotNil(t, got.TotalSupply)
		assert.Zero(t, want.TotalSupply.Cmp(got.TotalSupply), "totalSupply %s != %s", want.TotalSupply, got.TotalSupply)
	}
	w, g := *want, *got
	w.CreatedAt, w.UpdatedAt, w.TotalSupply = time.Time{}, time.Time{}, nil
	g.CreatedAt, g.UpdatedAt, g.TotalSupply = time.Time{}, time.Time{}, nil
	assert.Equal(t, w, g)
}

// testTokenMetadata checks TokenMetadataReader and TokenMetadataWriter:
// metadata comes back as saved, a missing token is port.ErrNotFound, tokens
// are listed and counted by standard (all of them for an empty standard)
// a page at a time (port.Page), SearchTokens matches names and symbols
// case-insensitively, and saving or deleting a token updates every reader.
func testTokenMetadata(t *testing.T, newStore NewStore) {
	ctx := context.Background()

	t.Run("NotFoundOnEmptyStore", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		_, err := s.GetTokenMetadata(ctx, tokensERC20a)
		assert.ErrorIs(t, err, port.ErrNotFound)
		list, _, err := s.ListTokensByStandard(ctx, "", port.FirstPage(10))
		require.NoError(t, err)
		assert.Empty(t, list)
		n, err := s.GetTokensCount(ctx, "")
		require.NoError(t, err)
		assert.Equal(t, 0, n)
		found, err := s.SearchTokens(ctx, "usdx", 10)
		require.NoError(t, err)
		assert.Empty(t, found)
	})

	t.Run("RoundTrip", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		ms := tokensMetadataSet()
		noSupply := tokensMetadata(tokensUnknown, port.TokenStandardERC20, "", "")
		noSupply.TotalSupply = nil
		tokensSaveAll(t, s, append(ms, noSupply))
		for _, want := range append(ms, noSupply) {
			got, err := s.GetTokenMetadata(ctx, want.Address)
			require.NoError(t, err, want.Address.Hex())
			assertTokenMetadata(t, want, got)
		}
	})

	t.Run("ListAndCountByStandard", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		ms := tokensMetadataSet()
		tokensSaveAll(t, s, ms)
		cases := []struct {
			std  port.TokenStandard
			want []common.Address
		}{
			{port.TokenStandardERC20, []common.Address{tokensERC20a, tokensERC20b}},
			{port.TokenStandardERC721, []common.Address{tokensERC721}},
			{port.TokenStandardERC1155, []common.Address{tokensERC1155}},
			{"", tokensAddresses(ms)},
		}
		for _, tc := range cases {
			list, _, err := s.ListTokensByStandard(ctx, tc.std, port.FirstPage(10))
			require.NoError(t, err, tc.std)
			assert.ElementsMatch(t, tc.want, tokensAddresses(list), "standard %q", tc.std)
			n, err := s.GetTokensCount(ctx, tc.std)
			require.NoError(t, err, tc.std)
			assert.Equal(t, len(tc.want), n, "standard %q", tc.std)
		}
		list, _, err := s.ListTokensByStandard(ctx, port.TokenStandardERC721, port.FirstPage(10))
		require.NoError(t, err)
		require.Len(t, list, 1)
		assertTokenMetadata(t, ms[2], list[0])
	})

	t.Run("UnknownStandardIsAStandard", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		tokensSaveAll(t, s, tokensMetadataSet())
		tokensSaveAll(t, s, []*port.TokenMetadata{tokensMetadata(tokensUnknown, port.TokenStandardUnknown, "Odd", "ODD")})
		list, _, err := s.ListTokensByStandard(ctx, port.TokenStandardUnknown, port.FirstPage(10))
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensUnknown}, tokensAddresses(list))
		n, err := s.GetTokensCount(ctx, port.TokenStandardUnknown)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
	})

	t.Run("Pagination", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		ms := tokensMetadataSet()
		tokensSaveAll(t, s, ms)
		all, _, err := s.ListTokensByStandard(ctx, "", port.FirstPage(10))
		require.NoError(t, err)
		require.Len(t, all, len(ms))

		byStandard := func(std port.TokenStandard) listPage[*port.TokenMetadata] {
			return func(page port.Page) ([]*port.TokenMetadata, string, error) {
				return s.ListTokensByStandard(ctx, std, page)
			}
		}
		address := func(m *port.TokenMetadata) common.Address { return m.Address }
		checkPaging(t, all, address, byStandard(""))
		checkCursorFromOtherList(t, byStandard(port.TokenStandardERC20), byStandard(port.TokenStandardERC721))

		page, _, err := s.ListTokensByStandard(ctx, port.TokenStandardERC20, port.Page{Limit: 1, Offset: 1})
		require.NoError(t, err)
		assert.Len(t, page, 1)
		page, next, err := s.ListTokensByStandard(ctx, "", port.Page{})
		require.NoError(t, err)
		assert.Len(t, page, len(ms), "limit 0 is no limit")
		assert.Empty(t, next)
	})

	t.Run("SearchTokens", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		tokensSaveAll(t, s, tokensMetadataSet())
		cases := []struct {
			query string
			want  []common.Address
		}{
			{"Stable Coin", []common.Address{tokensERC20a}},
			{"stable coin", []common.Address{tokensERC20a}},
			{"usdx", []common.Address{tokensERC20a}},
			{"WeTh", []common.Address{tokensERC20b}},
			{"nothing", nil},
		}
		for _, tc := range cases {
			found, err := s.SearchTokens(ctx, tc.query, 10)
			require.NoError(t, err, tc.query)
			assert.ElementsMatch(t, tc.want, tokensAddresses(found), tc.query)
		}
		found, err := s.SearchTokens(ctx, "", 10)
		require.NoError(t, err)
		assert.Empty(t, found, "an empty query matches nothing")
	})

	t.Run("SearchTokensOncePerToken", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		tokensSaveAll(t, s, []*port.TokenMetadata{
			tokensMetadata(tokensERC20a, port.TokenStandardERC20, "Gold", "GOLD"),
			tokensMetadata(tokensERC20b, port.TokenStandardERC20, "gold", "GLD"),
			tokensMetadata(tokensERC721, port.TokenStandardERC721, "Nuggets", "gold"),
		})
		found, err := s.SearchTokens(ctx, "gold", 10)
		require.NoError(t, err)
		assert.ElementsMatch(t, []common.Address{tokensERC20a, tokensERC20b, tokensERC721}, tokensAddresses(found),
			"a token matching by name and symbol is returned once")
		found, err = s.SearchTokens(ctx, "gold", 2)
		require.NoError(t, err)
		assert.Len(t, found, 2, "limit caps the results")
	})

	t.Run("SearchTokensPartialMatch", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		tokensSaveAll(t, s, tokensMetadataSet())
		for _, q := range []string{"stab", "coin", "able co", "usd", "SDX"} {
			found, err := s.SearchTokens(ctx, q, 10)
			require.NoError(t, err, q)
			assert.Equal(t, []common.Address{tokensERC20a}, tokensAddresses(found), q)
		}
	})

	t.Run("SaveUpdates", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		tokensSaveAll(t, s, tokensMetadataSet())
		renamed := tokensMetadata(tokensERC20a, port.TokenStandardERC20, "Renamed", "RNM")
		renamed.Decimals = 6
		require.NoError(t, s.SaveTokenMetadata(ctx, renamed))

		got, err := s.GetTokenMetadata(ctx, tokensERC20a)
		require.NoError(t, err)
		assertTokenMetadata(t, renamed, got)
		for _, q := range []string{"stable coin", "usdx"} {
			found, err := s.SearchTokens(ctx, q, 10)
			require.NoError(t, err)
			assert.Empty(t, found, "the old %q no longer matches", q)
		}
		found, err := s.SearchTokens(ctx, "rnm", 10)
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensERC20a}, tokensAddresses(found))
		n, err := s.GetTokensCount(ctx, "")
		require.NoError(t, err)
		assert.Equal(t, 4, n, "an update does not add a token")
		n, err = s.GetTokensCount(ctx, port.TokenStandardERC20)
		require.NoError(t, err)
		assert.Equal(t, 2, n)
	})

	t.Run("SaveChangesStandard", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		tokensSaveAll(t, s, tokensMetadataSet())
		require.NoError(t, s.SaveTokenMetadata(ctx, tokensMetadata(tokensERC20b, port.TokenStandardERC721, "Wrapped Ether", "WETH")))
		list, _, err := s.ListTokensByStandard(ctx, port.TokenStandardERC20, port.FirstPage(10))
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensERC20a}, tokensAddresses(list))
		n, err := s.GetTokensCount(ctx, port.TokenStandardERC20)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		list, _, err = s.ListTokensByStandard(ctx, port.TokenStandardERC721, port.FirstPage(10))
		require.NoError(t, err)
		assert.ElementsMatch(t, []common.Address{tokensERC721, tokensERC20b}, tokensAddresses(list))
	})

	t.Run("Delete", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		tokensSaveAll(t, s, tokensMetadataSet())
		require.NoError(t, s.DeleteTokenMetadata(ctx, tokensERC20a))

		_, err := s.GetTokenMetadata(ctx, tokensERC20a)
		assert.ErrorIs(t, err, port.ErrNotFound)
		list, _, err := s.ListTokensByStandard(ctx, port.TokenStandardERC20, port.FirstPage(10))
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensERC20b}, tokensAddresses(list))
		n, err := s.GetTokensCount(ctx, "")
		require.NoError(t, err)
		assert.Equal(t, 3, n)
		found, err := s.SearchTokens(ctx, "usdx", 10)
		require.NoError(t, err)
		assert.Empty(t, found)

		assert.NoError(t, s.DeleteTokenMetadata(ctx, tokensERC20a), "deleting a missing token is not an error")
	})

	t.Run("RejectsNil", func(t *testing.T) {
		s := open[tokenMetadataStore](t, newStore)
		var err error
		require.NotPanics(t, func() { err = s.SaveTokenMetadata(ctx, nil) })
		assert.Error(t, err)
	})
}

// Holders of the token holder fixtures.
var (
	tokensHolder1 = common.HexToAddress("0x0000000000000000000000000000000000001001")
	tokensHolder2 = common.HexToAddress("0x0000000000000000000000000000000000001002")
	tokensHolder3 = common.HexToAddress("0x0000000000000000000000000000000000001003")
	tokensHolder4 = common.HexToAddress("0x0000000000000000000000000000000000001004")
)

// tokensHolder returns a holder record.
func tokensHolder(token, holder common.Address, balance int64, block uint64) *port.TokenHolder {
	return &port.TokenHolder{TokenAddress: token, HolderAddress: holder, Balance: big.NewInt(balance), LastUpdatedAt: block}
}

// tokensHolderAddrs returns the holder addresses of records.
func tokensHolderAddrs(hs []*port.TokenHolder) []common.Address {
	out := make([]common.Address, 0, len(hs))
	for _, h := range hs {
		out = append(out, h.HolderAddress)
	}
	return out
}

// tokensHolderTokens returns the token addresses of records.
func tokensHolderTokens(hs []*port.TokenHolder) []common.Address {
	out := make([]common.Address, 0, len(hs))
	for _, h := range hs {
		out = append(out, h.TokenAddress)
	}
	return out
}

// assertTokenHolder compares two holder records.
func assertTokenHolder(t *testing.T, want, got *port.TokenHolder) {
	t.Helper()
	require.NotNil(t, got)
	assert.Equal(t, want.TokenAddress, got.TokenAddress)
	assert.Equal(t, want.HolderAddress, got.HolderAddress)
	require.NotNil(t, got.Balance)
	assert.Zero(t, want.Balance.Cmp(got.Balance), "balance %s != %s", want.Balance, got.Balance)
	assert.Equal(t, want.LastUpdatedAt, got.LastUpdatedAt)
}

// assertTokenBalance checks one holder's balance; want nil means no balance.
func assertTokenBalance(t *testing.T, s tokenHolderStore, token, holder common.Address, want *big.Int) {
	t.Helper()
	got, err := s.GetTokenBalance(context.Background(), token, holder)
	if want == nil {
		assert.ErrorIs(t, err, port.ErrNotFound, "holder %s has no balance", holder.Hex())
		return
	}
	require.NoError(t, err)
	assert.Zero(t, want.Cmp(got), "balance of %s: %s != %s", holder.Hex(), got, want)
}

// testTokenHolderIndex checks TokenHolderIndexReader and
// TokenHolderIndexWriter: holders are listed by balance (largest first) a
// page at a time (port.Page), a zero balance removes the holder, the holder
// count follows the holders, a missing balance is port.ErrNotFound, and an
// ERC-20 transfer moves balances (mints and burns use the zero address) and
// updates the token's statistics.
func testTokenHolderIndex(t *testing.T, newStore NewStore) {
	ctx := context.Background()

	t.Run("EmptyStore", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		hs, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		assert.Empty(t, hs)
		n, err := s.GetTokenHolderCount(ctx, tokensERC20a)
		require.NoError(t, err)
		assert.Equal(t, 0, n)
		assertTokenBalance(t, s, tokensERC20a, tokensHolder1, nil)
		hs, _, err = s.GetHolderTokens(ctx, tokensHolder1, port.FirstPage(10))
		require.NoError(t, err)
		assert.Empty(t, hs)
	})

	t.Run("MissingStatsAreNil", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		stats, err := s.GetTokenHolderStats(ctx, tokensERC20a)
		assert.ErrorIs(t, err, port.ErrNotFound)
		assert.Nil(t, stats)
	})

	t.Run("RoundTrip", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		want := tokensHolder(tokensERC20a, tokensHolder1, 42, 9)
		require.NoError(t, s.UpdateTokenHolder(ctx, want))
		assertTokenBalance(t, s, tokensERC20a, tokensHolder1, big.NewInt(42))
		assertTokenBalance(t, s, tokensERC20b, tokensHolder1, nil)
		assertTokenBalance(t, s, tokensERC20a, tokensHolder2, nil)

		hs, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		require.Len(t, hs, 1)
		assertTokenHolder(t, want, hs[0])
		hs, _, err = s.GetHolderTokens(ctx, tokensHolder1, port.FirstPage(10))
		require.NoError(t, err)
		require.Len(t, hs, 1)
		assertTokenHolder(t, want, hs[0])
	})

	t.Run("HoldersByBalanceDescending", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		big1 := new(big.Int).Lsh(big.NewInt(1), 200) // beyond 64 bits
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder1, 5, 1)))
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder2, 50, 1)))
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder3, 20, 1)))
		require.NoError(t, s.UpdateTokenHolder(ctx, &port.TokenHolder{TokenAddress: tokensERC20a, HolderAddress: tokensHolder4, Balance: big1, LastUpdatedAt: 1}))
		hs, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensHolder4, tokensHolder2, tokensHolder3, tokensHolder1}, tokensHolderAddrs(hs))
		assert.Zero(t, big1.Cmp(hs[0].Balance))

		// A balance change moves the holder.
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder1, 30, 2)))
		hs, _, err = s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensHolder4, tokensHolder2, tokensHolder1, tokensHolder3}, tokensHolderAddrs(hs),
			"an updated holder is listed once, at its new balance")
		assertTokenHolder(t, tokensHolder(tokensERC20a, tokensHolder1, 30, 2), hs[2])
	})

	t.Run("HoldersPagination", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		for i, h := range []common.Address{tokensHolder1, tokensHolder2, tokensHolder3, tokensHolder4} {
			require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, h, int64(10*(i+1)), 1)))
		}
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20b, tokensHolder1, 1, 1)))
		want := []common.Address{tokensHolder4, tokensHolder3, tokensHolder2, tokensHolder1}
		holders := func(token common.Address) listPage[*port.TokenHolder] {
			return func(page port.Page) ([]*port.TokenHolder, string, error) {
				return s.GetTokenHolders(ctx, token, page)
			}
		}
		all, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		assert.Equal(t, want, tokensHolderAddrs(all))
		checkPaging(t, all, func(h *port.TokenHolder) common.Address { return h.HolderAddress }, holders(tokensERC20a))
		checkCursorFromOtherList(t, holders(tokensERC20a), holders(tokensERC20b))

		hs, next, err := s.GetTokenHolders(ctx, tokensERC20a, port.Page{})
		require.NoError(t, err)
		assert.Equal(t, want, tokensHolderAddrs(hs), "limit 0 is no limit")
		assert.Empty(t, next)
	})

	t.Run("HoldersCursorSurvivesBalanceChange", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		for i, h := range []common.Address{tokensHolder1, tokensHolder2, tokensHolder3, tokensHolder4} {
			require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, h, int64(10*(i+1)), 1)))
		}
		hs, next, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(2))
		require.NoError(t, err)
		require.Equal(t, []common.Address{tokensHolder4, tokensHolder3}, tokensHolderAddrs(hs))
		// The holder the cursor ended at moves: the next page still
		// continues after the balance the cursor ended at (30).
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder3, 35, 2)))
		hs, _, err = s.GetTokenHolders(ctx, tokensERC20a, port.Page{After: next, Limit: 2})
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensHolder2, tokensHolder1}, tokensHolderAddrs(hs))
	})

	t.Run("HolderTokens", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		tokens := []common.Address{tokensERC20b, tokensERC20a, tokensERC721}
		for i, tok := range tokens {
			require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tok, tokensHolder1, int64(i+1), uint64(i))))
		}
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC1155, tokensHolder2, 1, 1)))

		all, _, err := s.GetHolderTokens(ctx, tokensHolder1, port.FirstPage(10))
		require.NoError(t, err)
		assert.ElementsMatch(t, tokens, tokensHolderTokens(all), "only the holder's own tokens")
		for _, h := range all {
			assert.Equal(t, tokensHolder1, h.HolderAddress)
		}

		held := func(holder common.Address) listPage[*port.TokenHolder] {
			return func(page port.Page) ([]*port.TokenHolder, string, error) {
				return s.GetHolderTokens(ctx, holder, page)
			}
		}
		checkPaging(t, all, func(h *port.TokenHolder) common.Address { return h.TokenAddress }, held(tokensHolder1))
		checkCursorFromOtherList(t, held(tokensHolder1), held(tokensHolder2))
		page, next, err := s.GetHolderTokens(ctx, tokensHolder1, port.Page{})
		require.NoError(t, err)
		assert.Len(t, page, len(tokens), "limit 0 is no limit")
		assert.Empty(t, next)
	})

	t.Run("TiesAndTokensInAddressOrder", func(t *testing.T) {
		// Addresses whose mixed-case (EIP-55) text orders unlike their bytes.
		s := open[tokenHolderStore](t, newStore)
		var addrs []common.Address
		for i := 0xa0; i < 0xc0; i++ {
			addrs = append(addrs, common.BytesToAddress([]byte{byte(i), byte(i)}))
		}
		for _, a := range slices.Backward(addrs) {
			require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, a, 7, 1)))
			require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(a, tokensHolder1, 7, 1)))
		}
		hs, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.Page{})
		require.NoError(t, err)
		assert.Equal(t, addrs, tokensHolderAddrs(hs), "equal balances in holder address order")
		held, _, err := s.GetHolderTokens(ctx, tokensHolder1, port.Page{})
		require.NoError(t, err)
		assert.Equal(t, addrs, tokensHolderTokens(held), "tokens in address order")
	})

	t.Run("ZeroBalanceRemovesHolder", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder1, 5, 1)))
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder2, 7, 1)))
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder1, 0, 2)))
		require.NoError(t, s.UpdateTokenHolder(ctx, &port.TokenHolder{TokenAddress: tokensERC20a, HolderAddress: tokensHolder2, LastUpdatedAt: 2}))

		assertTokenBalance(t, s, tokensERC20a, tokensHolder1, nil)
		assertTokenBalance(t, s, tokensERC20a, tokensHolder2, nil)
		hs, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		assert.Empty(t, hs)
		hs, _, err = s.GetHolderTokens(ctx, tokensHolder1, port.FirstPage(10))
		require.NoError(t, err)
		assert.Empty(t, hs)
		n, err := s.GetTokenHolderCount(ctx, tokensERC20a)
		require.NoError(t, err)
		assert.Equal(t, 0, n)

		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder3, 0, 3)),
			"a zero balance for an unknown holder is accepted")
		assertTokenBalance(t, s, tokensERC20a, tokensHolder3, nil)
	})

	t.Run("HolderCount", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		count := func() int {
			t.Helper()
			n, err := s.GetTokenHolderCount(ctx, tokensERC20a)
			require.NoError(t, err)
			return n
		}
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder1, 5, 1)))
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder2, 5, 1)))
		assert.Equal(t, 2, count())
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder1, 9, 2)))
		assert.Equal(t, 2, count(), "a balance change is not a new holder")
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20b, tokensHolder3, 5, 2)))
		assert.Equal(t, 2, count(), "holders of another token are not counted")
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder2, 0, 3)))
		assert.Equal(t, 1, count())
		require.NoError(t, s.UpdateTokenHolder(ctx, tokensHolder(tokensERC20a, tokensHolder2, 0, 4)))
		assert.Equal(t, 1, count(), "removing a removed holder changes nothing")
	})

	t.Run("Stats", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		want := &port.TokenHolderStats{TokenAddress: tokensERC20a, HolderCount: 3, TransferCount: 12, LastActivityAt: 40}
		require.NoError(t, s.UpdateTokenHolderStats(ctx, want))
		got, err := s.GetTokenHolderStats(ctx, tokensERC20a)
		require.NoError(t, err)
		assert.Equal(t, want, got)

		want = &port.TokenHolderStats{TokenAddress: tokensERC20a, HolderCount: 4, TransferCount: 13, LastActivityAt: 41}
		require.NoError(t, s.UpdateTokenHolderStats(ctx, want))
		got, err = s.GetTokenHolderStats(ctx, tokensERC20a)
		require.NoError(t, err)
		assert.Equal(t, want, got, "stats are replaced")
		n, err := s.GetTokenHolderCount(ctx, tokensERC20a)
		require.NoError(t, err)
		assert.Equal(t, 4, n, "the holder count follows the recorded stats")

		stats, err := s.GetTokenHolderStats(ctx, tokensERC20b)
		if err != nil {
			assert.ErrorIs(t, err, port.ErrNotFound)
		}
		assert.Nil(t, stats, "stats are per token")
	})

	t.Run("ProcessERC20Transfer", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		zero := common.Address{}
		transfer := func(from, to common.Address, value int64, block uint64) {
			t.Helper()
			require.NoError(t, s.ProcessERC20TransferForHolders(ctx, &port.ERC20Transfer{
				ContractAddress: tokensERC20a, From: from, To: to, Value: big.NewInt(value),
				TransactionHash: fixtureHash("erc20", block), BlockNumber: block,
			}))
		}
		transfer(zero, tokensHolder1, 100, 1) // mint
		transfer(tokensHolder1, tokensHolder2, 30, 2)
		transfer(tokensHolder2, tokensHolder2, 10, 3) // to self
		transfer(tokensHolder2, zero, 30, 4)          // burn

		assertTokenBalance(t, s, tokensERC20a, tokensHolder1, big.NewInt(70))
		assertTokenBalance(t, s, tokensERC20a, tokensHolder2, nil)
		assertTokenBalance(t, s, tokensERC20a, zero, nil)
		hs, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		require.Len(t, hs, 1, "the zero address is never a holder")
		assertTokenHolder(t, tokensHolder(tokensERC20a, tokensHolder1, 70, 2), hs[0])

		stats, err := s.GetTokenHolderStats(ctx, tokensERC20a)
		require.NoError(t, err)
		assert.Equal(t, &port.TokenHolderStats{TokenAddress: tokensERC20a, HolderCount: 1, TransferCount: 4, LastActivityAt: 4}, stats)
		n, err := s.GetTokenHolderCount(ctx, tokensERC20a)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
	})

	t.Run("ProcessERC20TransferOverdraw", func(t *testing.T) {
		// A sender whose earlier balance was not indexed never goes
		// negative; the receiver gets the full value.
		s := open[tokenHolderStore](t, newStore)
		require.NoError(t, s.ProcessERC20TransferForHolders(ctx, &port.ERC20Transfer{
			ContractAddress: tokensERC20a, From: tokensHolder1, To: tokensHolder2, Value: big.NewInt(5), BlockNumber: 1,
		}))
		assertTokenBalance(t, s, tokensERC20a, tokensHolder1, nil)
		assertTokenBalance(t, s, tokensERC20a, tokensHolder2, big.NewInt(5))
	})

	t.Run("ProcessERC20TransferReportsCorrections", func(t *testing.T) {
		// Every balance the store sets to a bound instead of what the events
		// add up to is reported with its token.
		s := open[tokenHolderStore](t, newStore)
		var corrected []common.Address
		ctx := port.WithHolderCorrections(ctx, func(token common.Address) { corrected = append(corrected, token) })
		process := func(token, from, to common.Address, v *big.Int) {
			t.Helper()
			require.NoError(t, s.ProcessERC20TransferForHolders(ctx, &port.ERC20Transfer{
				ContractAddress: token, From: from, To: to, Value: v, BlockNumber: 1,
			}))
		}
		zero := common.Address{}
		process(tokensERC20a, zero, tokensHolder1, big.NewInt(10))
		process(tokensERC20a, tokensHolder1, tokensHolder2, big.NewInt(10))
		process(tokensERC20a, tokensHolder2, zero, big.NewInt(10))
		assert.Empty(t, corrected, "balances the events explain")

		process(tokensERC20b, tokensHolder1, tokensHolder2, big.NewInt(5)) // the sender has nothing
		process(tokensERC20a, tokensHolder3, tokensHolder3, big.NewInt(1)) // to itself, without the balance
		process(tokensERC20b, zero, tokensHolder2, tokensMaxBalance())     // past the largest balance
		assert.Equal(t, []common.Address{tokensERC20b, tokensERC20a, tokensERC20b}, corrected)
	})

	t.Run("ProcessERC20TransferNilValue", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		var err error
		require.NotPanics(t, func() {
			err = s.ProcessERC20TransferForHolders(ctx, &port.ERC20Transfer{
				ContractAddress: tokensERC20a, From: tokensHolder1, To: tokensHolder2, BlockNumber: 1,
			})
		})
		require.NoError(t, err, "no value is a value of zero")
		assertTokenBalance(t, s, tokensERC20a, tokensHolder2, nil)
	})

	t.Run("ProcessERC20TransferBounds", func(t *testing.T) {
		// Events of a token that is not a plain ERC-20 can add up past what
		// a balance can be: it stays at 2^256-1, and holders stay ordered.
		s := open[tokenHolderStore](t, newStore)
		maxValue := tokensMaxBalance()
		mint := func(to common.Address, v *big.Int) {
			t.Helper()
			require.NoError(t, s.ProcessERC20TransferForHolders(ctx, &port.ERC20Transfer{
				ContractAddress: tokensERC20a, To: to, Value: v, BlockNumber: 1,
			}))
		}
		mint(tokensHolder1, maxValue)
		mint(tokensHolder1, big.NewInt(255))
		mint(tokensHolder2, maxValue)
		mint(tokensHolder3, new(big.Int).Sub(maxValue, big.NewInt(1)))
		assertTokenBalance(t, s, tokensERC20a, tokensHolder1, maxValue)
		hs, _, err := s.GetTokenHolders(ctx, tokensERC20a, port.FirstPage(10))
		require.NoError(t, err)
		assert.Equal(t, []common.Address{tokensHolder1, tokensHolder2, tokensHolder3}, tokensHolderAddrs(hs))
	})

	t.Run("ProcessERC20TransferMatchesModel", func(t *testing.T) {
		testTransfersAgainstModel(t, open[tokenHolderStore](t, newStore))
	})

	t.Run("RejectsNil", func(t *testing.T) {
		s := open[tokenHolderStore](t, newStore)
		var err error
		require.NotPanics(t, func() { err = s.UpdateTokenHolder(ctx, nil) })
		assert.Error(t, err)
		require.NotPanics(t, func() { err = s.UpdateTokenHolderStats(ctx, nil) })
		assert.Error(t, err)
		require.NotPanics(t, func() { err = s.ProcessERC20TransferForHolders(ctx, nil) })
		assert.Error(t, err)
	})
}

// tokensMaxBalance is the largest balance a token can hold, 2^256-1.
func tokensMaxBalance() *big.Int {
	return new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
}

// testTransfersAgainstModel processes random transfers, several a block and
// every other block in one block transaction, and compares the store with a
// map of balances after each block: self transfers, mints, burns, zero
// amounts, values up to 2^256-1, overdrafts and holders that reach zero and
// come back.
func testTransfersAgainstModel(t *testing.T, s tokenHolderStore) {
	ctx := context.Background()
	const blocks, perBlock = 40, 8
	tokens := []common.Address{tokensERC20a, tokensERC20b}
	holders := []common.Address{tokensHolder1, tokensHolder2, tokensHolder3, tokensHolder4}
	parties := append([]common.Address{{}}, holders...)
	maxValue := tokensMaxBalance()
	rng := rand.New(rand.NewPCG(1, 2)) // fixed: a failure repeats

	balances := map[common.Address]map[common.Address]*big.Int{}
	updated := map[common.Address]map[common.Address]uint64{}
	stats := map[common.Address]*port.TokenHolderStats{}
	for _, tok := range tokens {
		balances[tok], updated[tok] = map[common.Address]*big.Int{}, map[common.Address]uint64{}
	}
	balanceOf := func(tok, h common.Address) *big.Int {
		if v := balances[tok][h]; v != nil {
			return v
		}
		return new(big.Int)
	}
	set := func(tok, h common.Address, v *big.Int, block uint64) {
		if h == (common.Address{}) {
			return
		}
		if v.Sign() == 0 {
			delete(balances[tok], h)
			return
		}
		balances[tok][h], updated[tok][h] = v, block
	}

	for block := uint64(1); block <= blocks; block++ {
		blockCtx, commit := ctx, func() error { return nil }
		if txr, ok := s.(port.BlockTransactor); ok && block%2 == 0 {
			c, tx, err := txr.BeginBlock(ctx)
			require.NoError(t, err)
			defer tx.Rollback() // no-op after Commit
			blockCtx, commit = c, tx.Commit
		}
		for i := 0; i < perBlock; i++ {
			tok := tokens[rng.IntN(len(tokens))]
			from, to := parties[rng.IntN(len(parties))], parties[rng.IntN(len(parties))]
			var value *big.Int
			switch rng.IntN(6) {
			case 0:
				value = new(big.Int)
			case 1:
				value = new(big.Int).Set(maxValue)
			case 2:
				value = new(big.Int).Rsh(maxValue, 1)
			case 3:
				value = new(big.Int).Set(balanceOf(tok, from)) // empties the sender
			default:
				value = big.NewInt(rng.Int64N(100) + 1)
			}
			require.NoError(t, s.ProcessERC20TransferForHolders(blockCtx, &port.ERC20Transfer{
				ContractAddress: tok, From: from, To: to, Value: value, BlockNumber: block,
			}))
			down := new(big.Int).Sub(balanceOf(tok, from), value)
			if down.Sign() < 0 {
				down.SetInt64(0)
			}
			set(tok, from, down, block)
			up := new(big.Int).Add(balanceOf(tok, to), value)
			if up.Cmp(maxValue) > 0 {
				up.Set(maxValue)
			}
			set(tok, to, up, block)
			if stats[tok] == nil {
				stats[tok] = &port.TokenHolderStats{TokenAddress: tok}
			}
			stats[tok].TransferCount++
			stats[tok].LastActivityAt = block
		}
		require.NoError(t, commit())

		for _, tok := range tokens {
			var want []*port.TokenHolder
			for h, v := range balances[tok] {
				want = append(want, &port.TokenHolder{TokenAddress: tok, HolderAddress: h, Balance: v, LastUpdatedAt: updated[tok][h]})
			}
			slices.SortFunc(want, func(a, b *port.TokenHolder) int {
				if c := b.Balance.Cmp(a.Balance); c != 0 {
					return c
				}
				return a.HolderAddress.Cmp(b.HolderAddress)
			})
			got, _, err := s.GetTokenHolders(ctx, tok, port.Page{})
			require.NoError(t, err)
			require.Equal(t, holderRows(want), holderRows(got), "holders of %s after block %d", tok.Hex(), block)
			n, err := s.GetTokenHolderCount(ctx, tok)
			require.NoError(t, err)
			require.Equal(t, len(want), n, "holder count of %s after block %d", tok.Hex(), block)
			if stats[tok] != nil {
				stats[tok].HolderCount = len(want)
				st, err := s.GetTokenHolderStats(ctx, tok)
				require.NoError(t, err)
				require.Equal(t, stats[tok], st, "stats of %s after block %d", tok.Hex(), block)
			}
		}
		for _, h := range holders {
			var want []string
			for _, tok := range tokens { // address order
				if v := balances[tok][h]; v != nil {
					want = append(want, tok.Hex()+" "+v.String())
				}
			}
			got, _, err := s.GetHolderTokens(ctx, h, port.Page{})
			require.NoError(t, err)
			var have []string
			for _, th := range got {
				have = append(have, th.TokenAddress.Hex()+" "+th.Balance.String())
			}
			require.Equal(t, want, have, "tokens of %s after block %d", h.Hex(), block)
		}
	}
}

// holderRows is holders in a form that compares balances by value.
func holderRows(hs []*port.TokenHolder) []string {
	out := make([]string, 0, len(hs))
	for _, h := range hs {
		out = append(out, fmt.Sprintf("%s %s %d", h.HolderAddress.Hex(), h.Balance, h.LastUpdatedAt))
	}
	return out
}
