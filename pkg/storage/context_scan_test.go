package storage

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestScansStopOnAnEndedContext: a scan whose length grows with the stored
// data answers the context's error instead of running for no one.
func TestScansStopOnAnEndedContext(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()
	s := store.(*PebbleStorage)
	require.NoError(t, s.SetLatestHeight(t.Context(), 10))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var a common.Address
	var h common.Hash

	for name, scan := range map[string]func() error{
		"contracts count":   func() error { _, err := s.GetContractsCount(ctx); return err },
		"verified count":    func() error { _, err := s.CountVerifiedContracts(ctx); return err },
		"address balance":   func() error { _, err := s.GetAddressBalance(ctx, a, 10); return err },
		"address stats":     func() error { _, err := s.GetAddressStats(ctx, a); return err },
		"tokens count":      func() error { _, err := s.GetTokensCount(ctx, ""); return err },
		"token search":      func() error { _, err := s.SearchTokens(ctx, "a", 10); return err },
		"abi list":          func() error { _, err := s.ListABIs(ctx); return err },
		"holder count":      func() error { _, err := s.GetTokenHolderCount(ctx, a); return err },
		"userop count":      func() error { _, err := s.GetUserOpCount(ctx); return err },
		"userops by index":  func() error { _, err := s.GetUserOpsByTx(ctx, h); return err },
		"setcode by target": func() error { _, err := s.GetSetCodeAuthorizationsCountByTarget(ctx, a); return err },
		"setcode by signer": func() error { _, err := s.GetSetCodeAuthorizationsCountByAuthority(ctx, a); return err },
		"setcode count":     func() error { _, err := s.GetSetCodeTransactionCount(ctx); return err },
		"logs by address":   func() error { _, err := s.GetLogsByAddress(ctx, a, 0, 10); return err },
		"logs by topic": func() error {
			_, err := s.GetLogs(ctx, &port.LogFilter{ToBlock: 10, Topics: [][]common.Hash{{h}}})
			return err
		},
		"logs by range":       func() error { _, err := s.GetLogs(ctx, &port.LogFilter{ToBlock: 10}); return err },
		"module events":       func() error { _, err := s.GetModuleEventCount(ctx); return err },
		"dex ticks":           func() error { _, err := s.ListDexTicks(ctx, port.DexMarketKey{}); return err },
		"blocks":              func() error { _, err := s.GetBlocks(ctx, 0, 10); return err },
		"gas stats":           func() error { _, err := s.GetGasStatsByBlockRange(ctx, 0, 10); return err },
		"gas stats by sender": func() error { _, err := s.GetGasStatsByAddress(ctx, a, 0, 10); return err },
		"top by gas":          func() error { _, err := s.GetTopAddressesByGasUsed(ctx, 10, 0, 10); return err },
		"top by count":        func() error { _, err := s.GetTopAddressesByTxCount(ctx, 10, 0, 10); return err },
		"top miners":          func() error { _, err := s.GetTopMiners(ctx, 10, 0, 10); return err },
		"token balances":      func() error { _, err := s.GetTokenBalances(ctx, a, ""); return err },
		"cursor": func() error {
			c, err := s.NewCursor(ctx, []byte("/"), []byte("0"))
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			assert.False(t, c.First())
			return c.Error()
		},
	} {
		assert.ErrorIs(t, scan(), context.Canceled, name)
	}
}

// A context that ends during a scan ends it at the next step.
func TestCursorStopsWhenItsContextEnds(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()
	s := store.(*PebbleStorage)
	for _, k := range []string{"/t/a", "/t/b", "/t/c"} {
		require.NoError(t, s.Put(t.Context(), []byte(k), []byte("v")))
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := s.NewCursor(ctx, []byte("/t/"), []byte("/t0"))
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	require.True(t, c.First())
	cancel()
	assert.False(t, c.Next())
	assert.False(t, c.Valid())
	assert.ErrorIs(t, c.Error(), context.Canceled)
}
