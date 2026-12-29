package api

import (
	"context"
	"errors"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	gql "github.com/graphql-go/graphql"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/x/stablenet/consensus"
)

var errRead = errors.New("read failed")

// failingBackend reads the store but for what fail names.
type failingBackend struct {
	backend
	fail string
}

func (f failingBackend) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if f.fail == "block" {
		return nil, errRead
	}
	return f.backend.GetBlock(ctx, height)
}

func (f failingBackend) GetBlockSigners(ctx context.Context, number uint64) ([]common.Address, []common.Address, error) {
	if f.fail == "signers" {
		return nil, nil, errRead
	}
	return f.backend.GetBlockSigners(ctx, number)
}

func (f failingBackend) GetEpochInfoForBlock(ctx context.Context, number uint64) (*consensus.EpochInfo, error) {
	if f.fail == "epoch of block" {
		return nil, errRead
	}
	return f.backend.GetEpochInfoForBlock(ctx, number)
}

func (f failingBackend) GetEpochInfo(ctx context.Context, number uint64) (*consensus.EpochInfo, error) {
	if f.fail == "previous epoch" && number == 0 {
		return nil, errRead
	}
	return f.backend.GetEpochInfo(ctx, number)
}

// TestResolversReportAFailedRead: a resolver does not answer without the
// part it could not read.
func TestResolversReportAFailedRead(t *testing.T) {
	db, _, cleanup := setupTestConsensusStorage(t)
	defer cleanup()
	store := consensus.NewStore(db, zap.NewNop())
	require.NoError(t, db.SetBlock(t.Context(), &model.Block{Number: 100}))
	require.NoError(t, store.SaveWBFTBlockExtra(t.Context(), &consensus.WBFTBlockExtra{BlockNumber: 100}))
	for n := range uint64(2) {
		require.NoError(t, store.SaveEpochInfo(t.Context(), &consensus.EpochInfo{EpochNumber: n, BlockNumber: 100}))
	}

	for _, tc := range []struct {
		fail    string
		resolve func(*Schema) gql.FieldResolveFn
		args    map[string]interface{}
	}{
		{"signers", func(s *Schema) gql.FieldResolveFn { return s.resolveConsensusData }, map[string]interface{}{"blockNumber": "100"}},
		{"epoch of block", func(s *Schema) gql.FieldResolveFn { return s.resolveConsensusData }, map[string]interface{}{"blockNumber": "100"}},
		{"block", func(s *Schema) gql.FieldResolveFn { return s.resolveEpochInfo }, map[string]interface{}{"epochNumber": "1"}},
		{"previous epoch", func(s *Schema) gql.FieldResolveFn { return s.resolveEpochInfo }, map[string]interface{}{"epochNumber": "1"}},
		{"block", func(s *Schema) gql.FieldResolveFn { return s.resolveLatestEpochInfo }, nil},
		{"previous epoch", func(s *Schema) gql.FieldResolveFn { return s.resolveLatestEpochInfo }, nil},
		{"block", func(s *Schema) gql.FieldResolveFn { return s.resolveEpochs }, nil},
	} {
		s := &Schema{storage: failingBackend{backend: store, fail: tc.fail}, logger: zap.NewNop(),
			failure: func(_ string, err error, _ ...zap.Field) error { return err }}
		_, err := tc.resolve(s)(gql.ResolveParams{Context: t.Context(), Args: tc.args})
		require.ErrorIs(t, err, errRead, "failing %s", tc.fail)
	}
}
