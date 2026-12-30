package records

import (
	"context"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
)

type savedRows struct {
	port.DeclaredTableStore
	rows []*port.DeclaredRow
}

func (s *savedRows) SaveDeclaredRow(_ context.Context, r *port.DeclaredRow) error {
	s.rows = append(s.rows, r)
	return nil
}

// TestSaveRowSkipsAndCounts: a log over a limit writes nothing, is counted by
// its table and reason, and is logged once per reason.
func TestSaveRowSkipsAndCounts(t *testing.T) {
	plan, err := declared.Compile(declared.Spec{
		Sources: []declared.Source{{Name: "s", Address: "0x0000000000000000000000000000000000000001", Events: []string{"Noted(string text)"}}},
		Tables:  []declared.Table{{Name: "counted", Source: "s", Event: "Noted"}},
	})
	require.NoError(t, err)
	table := plan.Tables[0]
	table.Typed = &declared.Limits{Bytes: 3, Elements: 1}
	schema, err := table.Schema()
	require.NoError(t, err)
	str, err := abi.NewType("string", "", nil)
	require.NoError(t, err)

	store := &savedRows{}
	core, logs := observer.New(zap.WarnLevel)
	h := &handler{table: table, typed: store, schema: schema, warned: &sync.Map{}, logger: zap.New(core)}
	save := func(text string) {
		data, err := abi.Arguments{{Type: str}}.Pack(text)
		require.NoError(t, err)
		require.NoError(t, h.saveRow(context.Background(), &model.Block{Time: 7}, table, &model.Log{
			Topics: []common.Hash{crypto.Keccak256Hash([]byte("Noted(string)"))}, Data: data,
			BlockNumber: 1}))
	}
	for _, text := range []string{"abcd", "efgh", "a\x00", "ok"} {
		save(text)
	}
	require.Len(t, store.rows, 1)
	assert.Equal(t, "ok", store.rows[0].Fields[0].Value.Text)
	assert.Equal(t, 2.0, testutil.ToFloat64(skippedRows.WithLabelValues("counted", "bytes_over_limit")))
	assert.Equal(t, 1.0, testutil.ToFloat64(skippedRows.WithLabelValues("counted", "nul_character")))
	assert.Equal(t, 2, logs.Len(), "one warning for each reason")
}
