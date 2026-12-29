package api

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/graphql"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// noTimeIndex answers every block lookup by time with err.
type noTimeIndex struct {
	*storage.PebbleStorage
	err error
}

func (s noTimeIndex) GetBlockByTimestamp(context.Context, uint64) (*model.Block, error) {
	return nil, s.err
}

// A time without a block leaves the bound as the block arguments give it; a
// lookup that fails is an error, not statistics over a wider range.
func TestFeeDelegationTimeRange(t *testing.T) {
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	require.NoError(t, db.SetLatestHeight(t.Context(), 0))

	queries := []string{
		`{ feeDelegationStats(%s: "5") { totalFeeDelegatedTxs } }`,
		`{ topFeePayers(%s: "5") { totalCount } }`,
		`{ feePayerStats(address: "0x0000000000000000000000000000000000000001", %s: "5") { txCount } }`,
	}
	handlerOver := func(err error) *graphql.Handler {
		h, herr := graphql.NewHandler(noTimeIndex{db, err}, zap.NewNop())
		require.NoError(t, herr)
		return h
	}
	missing := handlerOver(port.ErrNotFound)
	broken := handlerOver(errors.New("time index unreadable"))
	for _, query := range queries {
		for _, arg := range []string{"fromTime", "toTime"} {
			q := fmt.Sprintf(query, arg)
			require.Empty(t, missing.ExecuteQuery(q, nil).Errors, q)
			result := broken.ExecuteQuery(q, nil)
			require.Len(t, result.Errors, 1, q)
			require.Contains(t, result.Errors[0].Message, arg, q)
		}
	}
}
