package history

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestTokenBalancesNativeCoin: the native coin contract's Transfer logs are
// never added up; its entry is the store's native balance, listed only when
// the chain defines the contract as a token and the balance is known.
func TestTokenBalancesNativeCoin(t *testing.T) {
	self, other, coin, token := common.Address{1}, common.Address{2}, common.Address{3}, common.Address{4}
	topic := func(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }
	transfer := func(contract common.Address, amount int64) *model.Log {
		return &model.Log{Address: contract, Data: common.BigToHash(big.NewInt(amount)).Bytes(),
			Topics: []common.Hash{transferTopic, topic(other), topic(self)}}
	}
	logs := []*model.Log{transfer(coin, 10), transfer(token, 7)}
	complete := map[string]port.FeatureState{balanceFeature: {Active: true}}
	known := map[common.Address]chains.KnownToken{coin: {Name: "Coin", Symbol: "CN", Decimals: 18, NativeView: true}}
	broken := errors.New("broken")

	type result = map[common.Address]string
	for name, c := range map[string]struct {
		undefined bool // the chain does not define the coin as a token
		noLogs    bool
		journal   bool
		states    map[string]port.FeatureState
		statesErr error
		balance   int64
		readErr   error
		tokenType string
		want      result
		read      bool // whether the balance is read
		wantErr   bool
	}{
		"balance instead of the logs": {states: complete, balance: 42, want: result{coin: "42", token: "7"}, read: true},
		"no logs at all":              {noLogs: true, states: complete, balance: 42, want: result{coin: "42"}, read: true},
		"zero balance":                {states: complete, want: result{token: "7"}, read: true},
		"not a token":                 {undefined: true, states: complete, balance: 42, want: result{token: "7"}},
		"feature absent":              {balance: 42, want: result{token: "7"}},
		"feature off":                 {states: map[string]port.FeatureState{balanceFeature: {Through: 5}}, balance: 42, want: result{token: "7"}},
		"feature with a gap":          {states: map[string]port.FeatureState{balanceFeature: {Active: true, Gap: &port.BlockRange{To: 1}}}, balance: 42, want: result{token: "7"}},
		"states unreadable":           {statesErr: broken, balance: 42, wantErr: true},
		"journal, feature off":        {journal: true, balance: 42, want: result{coin: "42", token: "7"}, read: true},
		"journal ignores the states":  {journal: true, statesErr: broken, balance: 42, want: result{coin: "42", token: "7"}, read: true},
		"journal does not cover":      {journal: true, readErr: port.ErrExecutionCoverage, want: result{token: "7"}, read: true},
		"journal read fails":          {journal: true, readErr: broken, read: true, wantErr: true},
		"balance read fails":          {states: complete, readErr: broken, read: true, wantErr: true},
		"ERC20":                       {states: complete, balance: 42, tokenType: "ERC20", want: result{coin: "42", token: "7"}, read: true},
		"ERC721 reads no balance":     {states: complete, balance: 42, tokenType: "ERC721", want: result{}},
		"ERC1155 reads no balance":    {states: complete, balance: 42, tokenType: "ERC1155", want: result{}},
	} {
		t.Run(name, func(t *testing.T) {
			s := &blockSource{receipts: []*model.Receipt{{Logs: logs}}}
			if c.noLogs {
				s.receipts = nil
			}
			defs := known
			if c.undefined {
				defs = nil
			}
			reads := 0
			native := NewNativeCoin(coin, defs)
			native.Journal = c.journal
			native.FeatureStates = func(context.Context) (map[string]port.FeatureState, error) { return c.states, c.statesErr }
			native.Balance = func(_ context.Context, addr common.Address, height uint64) (*big.Int, error) {
				reads++
				require.Equal(t, self, addr)
				require.Zero(t, height, "the latest balance, as addressBalance reads it")
				if c.readErr != nil {
					return nil, c.readErr
				}
				return big.NewInt(c.balance), nil
			}
			described := func(_ context.Context, tb *port.TokenBalance) {
				require.False(t, c.undefined && tb.ContractAddress == coin, "an unlisted coin is not described")
				if d, ok := defs[tb.ContractAddress]; ok {
					tb.Symbol = d.Symbol
				}
			}
			got, err := TokenBalances(t.Context(), s, self, c.tokenType, native, described)
			require.Equal(t, c.read, reads == 1, "balance reads: %d", reads)
			if c.wantErr {
				require.ErrorIs(t, err, broken)
				return
			}
			require.NoError(t, err)
			amounts := result{}
			for _, b := range got {
				amounts[b.ContractAddress] = b.Balance.String()
				require.Equal(t, string(port.TokenStandardERC20), b.TokenType)
				if b.ContractAddress == coin {
					require.Equal(t, "CN", b.Symbol)
				}
			}
			require.Equal(t, c.want, amounts)
		})
	}
}

// TestTokenBalancesNativeView: a token the chain defines as a view of the
// native balance lists that balance at its own decimals, truncated. Neither
// its Transfer logs nor those of the native coin contract are added up.
func TestTokenBalancesNativeView(t *testing.T) {
	self, other := common.Address{1}, common.Address{2}
	emitter, token := common.Address{3}, common.Address{4}
	usd, wide := common.Address{5}, common.Address{6}
	topic := func(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }
	transfer := func(contract common.Address, amount int64) *model.Log {
		return &model.Log{Address: contract, Data: common.BigToHash(big.NewInt(amount)).Bytes(),
			Topics: []common.Hash{transferTopic, topic(other), topic(self)}}
	}
	logs := []*model.Log{transfer(emitter, 10), transfer(token, 7), transfer(usd, 9), transfer(wide, 8)}
	complete := map[string]port.FeatureState{balanceFeature: {Active: true}}
	views := map[common.Address]chains.KnownToken{
		usd:  {Decimals: 6, NativeView: true},
		wide: {Decimals: 18, NativeView: true},
	}
	big18, ok := new(big.Int).SetString("1234567999999999999", 10)
	require.True(t, ok)

	type entry struct {
		contract common.Address
		balance  string
	}
	for name, c := range map[string]struct {
		known   map[common.Address]chains.KnownToken
		balance *big.Int // nil: the store cannot tell
		want    []entry  // after the log-summed tokens
		reads   int
	}{
		"truncated, views in address order": {known: views, balance: big18,
			want: []entry{{usd, "1234567"}, {wide, "1234567999999999999"}}, reads: 1},
		"one unit":            {known: views, balance: big.NewInt(1_000_000_000_000), want: []entry{{usd, "1"}, {wide, "1000000000000"}}, reads: 1},
		"dust below one unit": {known: views, balance: big.NewInt(999_999_999_999), want: []entry{{wide, "999999999999"}}, reads: 1},
		"zero":                {known: views, balance: new(big.Int), reads: 1},
		"unknown balance":     {known: views, reads: 0},
		"not a view keeps its logs": {
			known:   map[common.Address]chains.KnownToken{usd: {Name: "U", Decimals: 6}, wide: views[wide]},
			balance: big.NewInt(5_000_000_000_000),
			want:    []entry{{wide, "5000000000000"}}, reads: 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := &blockSource{receipts: []*model.Receipt{{Logs: logs}}}
			native := NewNativeCoin(emitter, c.known)
			reads := 0
			states := complete
			if c.balance == nil {
				states = nil
			}
			native.FeatureStates = func(context.Context) (map[string]port.FeatureState, error) { return states, nil }
			native.Balance = func(context.Context, common.Address, uint64) (*big.Int, error) {
				reads++
				return new(big.Int).Set(c.balance), nil
			}
			got, err := TokenBalances(t.Context(), s, self, "", native, nil)
			require.NoError(t, err)
			require.Equal(t, c.reads, reads)

			var listed []entry
			logged := map[common.Address]string{}
			for _, b := range got {
				if k, ok := c.known[b.ContractAddress]; ok && k.NativeView {
					listed = append(listed, entry{b.ContractAddress, b.Balance.String()})
					continue
				}
				require.Empty(t, listed, "log-summed tokens come first")
				logged[b.ContractAddress] = b.Balance.String()
			}
			want := map[common.Address]string{token: "7"}
			if !c.known[usd].NativeView && c.known != nil {
				want[usd] = "9"
			}
			require.Equal(t, want, logged)
			require.Equal(t, c.want, listed)
		})
	}
}

// metadataStore is the stored metadata of DescribeToken.
type metadataStore struct{ md *port.TokenMetadata }

func (s metadataStore) GetTokenMetadata(context.Context, common.Address) (*port.TokenMetadata, error) {
	if s.md == nil {
		return nil, port.ErrNotFound
	}
	return s.md, nil
}

func (s metadataStore) ListTokensByStandard(context.Context, port.TokenStandard, port.Page) ([]*port.TokenMetadata, string, error) {
	return nil, "", nil
}

func (s metadataStore) GetTokensCount(context.Context, port.TokenStandard) (int, error) {
	return 0, nil
}

func (s metadataStore) SearchTokens(context.Context, string, int) ([]*port.TokenMetadata, error) {
	return nil, nil
}

func (s metadataStore) SaveTokenMetadata(context.Context, *port.TokenMetadata) error { return nil }

func (s metadataStore) DeleteTokenMetadata(context.Context, common.Address) error { return nil }

type metadataFetcher struct {
	md  *port.TokenMetadata
	err error
}

func (f metadataFetcher) FetchTokenMetadata(context.Context, common.Address) (*port.TokenMetadata, error) {
	return f.md, f.err
}

// TestDescribeTokenWithoutAKnownName: a known token without name and symbol
// takes them from the stored metadata, then the node; its decimals stay the
// known ones, and a native view stays an ERC20.
func TestDescribeTokenWithoutAKnownName(t *testing.T) {
	contract := common.Address{5}
	stored := &port.TokenMetadata{Address: contract, Name: "Stored", Symbol: "ST", Decimals: 9, Standard: port.TokenStandardERC721}
	fetched := &port.TokenMetadata{Address: contract, Name: "Node", Symbol: "ND", Decimals: 2, Standard: port.TokenStandardERC20}
	unnamed := chains.KnownToken{Decimals: 6, NativeView: true}

	for name, c := range map[string]struct {
		known      chains.KnownToken
		stored     *port.TokenMetadata
		fetcher    port.TokenMetadataFetcher
		wantName   string
		wantSymbol string
		wantType   string
	}{
		"stored":      {unnamed, stored, metadataFetcher{md: fetched}, "Stored", "ST", "ERC20"},
		"node":        {unnamed, nil, metadataFetcher{md: fetched}, "Node", "ND", "ERC20"},
		"node fails":  {unnamed, nil, metadataFetcher{err: errors.New("down")}, "", "", "ERC20"},
		"no fetcher":  {unnamed, nil, nil, "", "", "ERC20"},
		"named wins":  {chains.KnownToken{Name: "Coin", Symbol: "CN", Decimals: 6}, stored, nil, "Coin", "CN", "ERC20"},
		"symbol only": {chains.KnownToken{Symbol: "CN", Decimals: 6}, stored, nil, "", "CN", "ERC20"},
		"not a view":  {chains.KnownToken{Decimals: 6}, stored, nil, "Stored", "ST", "ERC721"},
	} {
		t.Run(name, func(t *testing.T) {
			tb := &port.TokenBalance{ContractAddress: contract, TokenType: string(port.TokenStandardERC20)}
			DescribeToken(t.Context(), tb, map[common.Address]chains.KnownToken{contract: c.known},
				metadataStore{md: c.stored}, c.fetcher, zap.NewNop())
			require.Equal(t, c.wantName, tb.Name)
			require.Equal(t, c.wantSymbol, tb.Symbol)
			require.Equal(t, c.wantType, tb.TokenType)
			require.NotNil(t, tb.Decimals)
			require.Equal(t, 6, *tb.Decimals)

			// Left for later, only what needs the node is, and the outcome
			// is the same.
			ctx, later := port.WithLaterTokens(t.Context())
			split := &port.TokenBalance{ContractAddress: contract, TokenType: string(port.TokenStandardERC20)}
			store := &metadataStore{md: c.stored}
			DescribeToken(ctx, split, map[common.Address]chains.KnownToken{contract: c.known}, store, c.fetcher, zap.NewNop())
			store.md = stored // since the snapshot
			require.Equal(t, c.fetcher != nil && c.stored == nil, later.Has(contract))
			later.Describe(t.Context(), split)
			require.Equal(t, tb, split)
		})
	}
}
