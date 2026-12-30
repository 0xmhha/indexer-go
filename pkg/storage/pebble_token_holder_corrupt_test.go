package storage

import (
	"context"
	"math/big"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// A holder or stats record that cannot be read is an error of the transfer:
// counting on from zero would replace the stored balance or counts.
func TestProcessERC20TransferReportsUnreadableRecords(t *testing.T) {
	ctx := context.Background()
	token := common.HexToAddress("0x2001")
	alice, bob := common.HexToAddress("0xa1"), common.HexToAddress("0xb0")
	transfer := &port.ERC20Transfer{ContractAddress: token, From: alice, To: bob, Value: big.NewInt(1), BlockNumber: 2}

	for name, key := range map[string][]byte{
		"sender":    TokenHolderKey(token, alice),
		"recipient": TokenHolderKey(token, bob),
		"stats":     TokenHolderStatsKey(token),
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestPebble(t)
			require.NoError(t, s.db.Set(key, []byte("{"), pebble.Sync))
			assert.Error(t, s.ProcessERC20TransferForHolders(ctx, transfer))
			value, closer, err := s.db.Get(key)
			require.NoError(t, err)
			defer func() { _ = closer.Close() }()
			assert.Equal(t, "{", string(value), "the unreadable record is left as it is")
		})
	}
}

// A stored balance that is no number is as unreadable as broken JSON.
func TestTokenHolderUnreadableBalance(t *testing.T) {
	ctx := context.Background()
	token := common.HexToAddress("0x2001")
	alice, bob := common.HexToAddress("0xa1"), common.HexToAddress("0xb0")
	s := newTestPebble(t)
	key := TokenHolderKey(token, alice)
	require.NoError(t, s.db.Set(key, []byte(`{"balance":"12x"}`), pebble.Sync))

	_, err := s.GetTokenBalance(ctx, token, alice)
	assert.Error(t, err)
	assert.Error(t, s.ProcessERC20TransferForHolders(ctx,
		&port.ERC20Transfer{ContractAddress: token, From: alice, To: bob, Value: big.NewInt(1), BlockNumber: 2}))
	assertStored(t, s, key, `{"balance":"12x"}`)
}

func TestUpdateTokenHolderReportsUnreadableRecord(t *testing.T) {
	ctx := context.Background()
	token, alice := common.HexToAddress("0x2001"), common.HexToAddress("0xa1")
	s := newTestPebble(t)
	key := TokenHolderKey(token, alice)
	require.NoError(t, s.db.Set(key, []byte("{"), pebble.Sync))

	assert.Error(t, s.UpdateTokenHolder(ctx,
		&port.TokenHolder{TokenAddress: token, HolderAddress: alice, Balance: big.NewInt(1)}))
	assertStored(t, s, key, "{")
}

// Between two holders that exist, only the transfer count reads the stats.
func TestProcessERC20TransferReportsUnreadableStatsBetweenHolders(t *testing.T) {
	ctx := context.Background()
	token := common.HexToAddress("0x2001")
	alice, bob := common.HexToAddress("0xa1"), common.HexToAddress("0xb0")
	s := newTestPebble(t)
	move := func(from, to common.Address, value int64) error {
		return s.ProcessERC20TransferForHolders(ctx,
			&port.ERC20Transfer{ContractAddress: token, From: from, To: to, Value: big.NewInt(value), BlockNumber: 1})
	}
	require.NoError(t, move(common.Address{}, alice, 10))
	require.NoError(t, move(common.Address{}, bob, 10))
	require.NoError(t, s.db.Set(TokenHolderStatsKey(token), []byte("{"), pebble.Sync))

	assert.Error(t, move(alice, bob, 1))
	assertStored(t, s, TokenHolderStatsKey(token), "{")
}

func assertStored(t *testing.T, s *PebbleStorage, key []byte, want string) {
	t.Helper()
	value, closer, err := s.db.Get(key)
	require.NoError(t, err)
	defer func() { _ = closer.Close() }()
	assert.Equal(t, want, string(value), "the unreadable record is left as it is")
}
