package storage

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// TestRecentOffsetPageDecodesOnlyItsRecords: a page of the recent lists at an
// offset reads the records of the page alone. Every other record is made
// undecodable, which the store logs when it reads one.
func TestRecentOffsetPageDecodesOnlyItsRecords(t *testing.T) {
	s := newTestPebble(t)
	ctx := context.Background()
	const total, offset, limit = 300, 200, 10
	account := common.HexToAddress("0x00000000000000000000000000000000000000a1")
	for i := 1; i <= total; i++ {
		n := big.NewInt(int64(i))
		require.NoError(t, s.SaveUserOp(ctx, &userop.UserOperation{
			Hash: common.BigToHash(n), Sender: account, BlockNumber: uint64(i), TransactionHash: common.BigToHash(n),
		}))
		require.NoError(t, s.SaveInstalledModule(ctx, &port.InstalledModule{
			Account: account, Module: common.BigToAddress(n), InstalledAt: uint64(i), Active: true,
		}))
	}
	// Newest first: the page holds entries total-offset down to
	// total-offset-limit+1.
	for i := 1; i <= total; i++ {
		if i <= total-offset && i > total-offset-limit {
			continue
		}
		n := big.NewInt(int64(i))
		require.NoError(t, s.db.Set(UserOpKey(common.BigToHash(n)), []byte("x"), nil))
		require.NoError(t, s.db.Set(ModuleKey(account, common.BigToAddress(n)), []byte("x"), nil))
	}
	core, logs := observer.New(zap.WarnLevel)
	s.logger = zap.New(core)

	ops, next, err := s.GetRecentUserOps(ctx, port.Page{Offset: offset, Limit: limit})
	require.NoError(t, err)
	require.Len(t, ops, limit)
	assert.Equal(t, uint64(total-offset), ops[0].BlockNumber)
	assert.NotEmpty(t, next)

	modules, next, err := s.GetRecentModuleEvents(ctx, port.Page{Offset: offset, Limit: limit})
	require.NoError(t, err)
	require.Len(t, modules, limit)
	assert.Equal(t, uint64(total-offset), modules[0].InstalledAt)
	assert.NotEmpty(t, next)

	assert.Zero(t, logs.Len(), "no record outside the page was read")
}
