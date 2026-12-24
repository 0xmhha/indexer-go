package graphql

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// rangeQueryTimeout bounds a query over a two-height range.
const rangeQueryTimeout = 2 * time.Second

// Block ranges that reach the largest height keep their limits.
func TestBlockRangesEndAtTheLargestHeight(t *testing.T) {
	handler, err := NewHandler(&mockStorage{latestHeight: 1000}, zap.NewNop())
	require.NoError(t, err)

	t.Run("blocksRange reads at most 100 blocks", func(t *testing.T) {
		result := handler.ExecuteQuery(`{ blocksRange(startNumber: "0", endNumber: "18446744073709551615") { endNumber } }`, nil)
		require.Empty(t, result.Errors)
		data := result.Data.(map[string]interface{})["blocksRange"].(map[string]interface{})
		require.Equal(t, "99", data["endNumber"])
	})

	queries := map[string]string{
		"transactions": `{ transactions(filter: {blockNumberFrom: "18446744073709551614", blockNumberTo: "18446744073709551615"}) { totalCount } }`,
		"logs":         `{ logs(filter: {blockNumberFrom: "18446744073709551614", blockNumberTo: "18446744073709551615"}) { totalCount } }`,
	}
	for name, query := range queries {
		t.Run(name+" reads its range once", func(t *testing.T) {
			done := make(chan int, 1)
			go func() { done <- len(handler.ExecuteQuery(query, nil).Errors) }()
			select {
			case errs := <-done:
				require.Zero(t, errs)
			case <-time.After(rangeQueryTimeout):
				t.Fatal("the query did not end")
			}
		})
	}
}
