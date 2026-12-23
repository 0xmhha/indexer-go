package postgres

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestRecentOffsetPageReturnsOnlyItsRows: the database skips the entries
// before a page of the recent lists and returns the page and one row more,
// which tells whether another page follows.
func TestRecentOffsetPageReturnsOnlyItsRows(t *testing.T) {
	seed := newTestStore(t)
	ctx := context.Background()
	const total, offset, limit = 300, 200, 10
	account := common.HexToAddress("0x00000000000000000000000000000000000000a1")
	ops := make([]*userop.UserOperation, total)
	for i := range ops {
		n := big.NewInt(int64(i + 1))
		ops[i] = &userop.UserOperation{
			Hash: common.BigToHash(n), Sender: account, BlockNumber: uint64(i + 1), TransactionHash: common.BigToHash(n),
		}
		require.NoError(t, seed.SaveInstalledModule(ctx, &port.InstalledModule{
			Account: account, Module: common.BigToAddress(n), InstalledAt: uint64(i + 1), Active: true,
		}))
	}
	require.NoError(t, seed.SaveUserOps(ctx, ops))
	s, tracer := openCountingStore(t, seed)

	before := tracer.rows.Load()
	page, _, err := s.GetRecentUserOps(ctx, port.Page{Offset: offset, Limit: limit})
	require.NoError(t, err)
	require.Len(t, page, limit)
	require.Equal(t, uint64(total-offset), page[0].BlockNumber)
	require.Equal(t, int64(limit+1), tracer.rows.Load()-before)

	before = tracer.rows.Load()
	modules, _, err := s.GetRecentModuleEvents(ctx, port.Page{Offset: offset, Limit: limit})
	require.NoError(t, err)
	require.Len(t, modules, limit)
	require.Equal(t, int64(limit+1), tracer.rows.Load()-before)
}
