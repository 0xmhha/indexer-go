package history

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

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
	known := map[common.Address]chains.KnownToken{coin: {Name: "Coin", Symbol: "CN", Decimals: 18}}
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
			native := NewNativeCoin(&coin, defs)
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
