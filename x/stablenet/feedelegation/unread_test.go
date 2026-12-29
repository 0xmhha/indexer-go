package feedelegation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

// failingReads answers from Backend until a read is told to fail.
type failingReads struct {
	Backend
	block, receipt func() error
}

func (f failingReads) GetBlock(ctx context.Context, height uint64) (*model.Block, error) {
	if f.block != nil {
		return nil, f.block()
	}
	return f.Backend.GetBlock(ctx, height)
}

func (f failingReads) GetReceipt(ctx context.Context, hash common.Hash) (*model.Receipt, error) {
	if f.receipt != nil {
		return nil, f.receipt()
	}
	return f.Backend.GetReceipt(ctx, hash)
}

// A block or receipt that is not stored is left out of the statistics; one
// that cannot be read is an error.
func TestStatsReportUnreadData(t *testing.T) {
	raw, err := os.ReadFile("../testdata/live_vectors.json")
	require.NoError(t, err)
	var v struct {
		Blocks map[string]json.RawMessage `json:"blocks"`
	}
	require.NoError(t, json.Unmarshal(raw, &v))
	b, err := stablenet.New().DecodeBlock(v.Blocks["33"])
	require.NoError(t, err)
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	require.NoError(t, db.SetBlock(t.Context(), b))
	require.NoError(t, db.SetLatestHeight(t.Context(), 33))

	broken := errors.New("stored value does not decode")
	fails := func(err error) func() error { return func() error { return err } }

	// Blocks below 33 and the receipts are not stored.
	stats, err := NewStats(db).GetFeeDelegationStats(t.Context(), 30, 33)
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.TotalFeeDelegatedTxs)
	require.Zero(t, stats.TotalFeesSaved.Sign())

	_, err = NewStats(failingReads{Backend: db, block: fails(broken)}).GetFeeDelegationStats(t.Context(), 33, 33)
	require.ErrorIs(t, err, broken)
	_, err = NewStats(failingReads{Backend: db, receipt: fails(broken)}).GetFeeDelegationStats(t.Context(), 33, 33)
	require.ErrorIs(t, err, broken)
	_, _, err = NewStats(failingReads{Backend: db, receipt: fails(broken)}).GetTopFeePayers(t.Context(), 10, 33, 33)
	require.ErrorIs(t, err, broken)

	// The context ends during a read of the last block.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ends := func() error { cancel(); return ctx.Err() }
	_, err = NewStats(failingReads{Backend: db, receipt: ends}).GetFeeDelegationStats(ctx, 33, 33)
	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "receipt")
}
