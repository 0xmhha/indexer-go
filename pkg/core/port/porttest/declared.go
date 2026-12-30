package porttest

import (
	"context"
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/declared"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// DeclaredSpec declares the table DeclaredTables writes, "items". The store
// it checks must have been opened with it as a version 2 table.
func DeclaredSpec() declared.Spec {
	return declared.Spec{
		Sources: []declared.Source{{Name: "s", Address: dexManager.Hex(), Events: []string{
			"Item(int256 indexed id, address owner, bool open, bytes data, string note, uint8[] tags)"}}},
		Tables: []declared.Table{{Name: "items", Source: "s", Event: "Item", Keys: [][]string{{"id"}}}},
	}
}

// DeclaredTables checks DeclaredTableStore against a store opened with the
// table of DeclaredSpec: rows read back as written, a row written again is
// kept, rows are found by range and order across pages, and a reset empties
// the table, which is written again. It is not part of Run, whose stores
// have no declared table.
func DeclaredTables(t *testing.T, newStore NewStore) {
	ctx := context.Background()
	maxInt := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(1))
	minInt := new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 255))
	row := func(block uint64, index uint, id *big.Int, data []byte, note, tags string) *port.DeclaredRow {
		return &port.DeclaredRow{Table: "items", BlockNumber: block, BlockTime: 1_700_000_000 + block,
			TxHash: fixtureHash("item", block<<8|uint64(index)), LogIndex: index, Address: dexManager,
			Fields: []port.DeclaredField{
				{Column: "id", Kind: query.KindNumeric, Value: port.RelationalValue{Numeric: id}},
				{Column: "owner", Kind: query.KindBytes, Value: port.RelationalValue{Bytes: common.Address{1}.Bytes()}},
				{Column: "open", Kind: query.KindBool, Value: port.RelationalValue{Bool: true}},
				{Column: "data", Kind: query.KindBytes, Value: port.RelationalValue{Bytes: data}},
				{Column: "note", Kind: query.KindText, Value: port.RelationalValue{Text: note}},
				{Column: "tags", Kind: query.KindJSON, Value: port.RelationalValue{Text: tags}},
			}}
	}
	list := func(t *testing.T, s port.DeclaredTableStore, q port.DeclaredQuery) []string {
		t.Helper()
		q.Table = "items"
		if q.Limit == 0 {
			q.Limit = 2
		}
		var out []string
		for {
			rows, next, err := s.ListDeclaredRows(ctx, q)
			require.NoError(t, err)
			for _, r := range rows {
				out = append(out, fmt.Sprintf("%d/%d", r.BlockNumber, r.LogIndex))
			}
			if next == "" {
				return out
			}
			q.After = next
		}
	}

	s := open[port.DeclaredTableStore](t, newStore)
	rows, next, err := s.ListDeclaredRows(ctx, port.DeclaredQuery{Table: "items", Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.Empty(t, next)

	first := row(5, 2, maxInt, []byte{}, "text", `["1", "2"]`)
	saved := []*port.DeclaredRow{
		row(9, 1, big.NewInt(3), []byte{0}, `'); DROP TABLE blocks; --`, `[]`),
		first,
		row(5, 0, minInt, []byte{1, 2}, "", `[]`),
		row(7, 3, big.NewInt(3), nil, "é", `[]`),
	}
	for _, r := range saved {
		require.NoError(t, s.SaveDeclaredRow(ctx, r))
	}
	require.NoError(t, s.SaveDeclaredRow(ctx, row(5, 2, big.NewInt(0), nil, "other", `[]`)), "written again")

	rows, _, err = s.ListDeclaredRows(ctx, port.DeclaredQuery{Table: "items", Limit: 10})
	require.NoError(t, err)
	require.Len(t, rows, 4)
	got := rows[1]
	assert.Equal(t, first.TxHash, got.TxHash, "the row stored first is kept")
	assert.Equal(t, []any{first.BlockNumber, first.BlockTime, first.LogIndex, first.Address},
		[]any{got.BlockNumber, got.BlockTime, got.LogIndex, got.Address})
	require.Len(t, got.Fields, 6)
	assert.Zero(t, maxInt.Cmp(got.Fields[0].Value.Numeric))
	assert.Equal(t, common.Address{1}.Bytes(), got.Fields[1].Value.Bytes)
	assert.True(t, got.Fields[2].Value.Bool)
	assert.Empty(t, got.Fields[3].Value.Bytes)
	assert.Equal(t, "text", got.Fields[4].Value.Text)
	assert.JSONEq(t, `["1", "2"]`, got.Fields[5].Value.Text)
	assert.Zero(t, minInt.Cmp(rows[0].Fields[0].Value.Numeric))

	assert.Equal(t, []string{"5/0", "5/2", "7/3", "9/1"}, list(t, s, port.DeclaredQuery{}))
	assert.Equal(t, []string{"9/1", "7/3", "5/2", "5/0"}, list(t, s, port.DeclaredQuery{Descending: true}))
	assert.Equal(t, []string{"5/0", "7/3", "9/1", "5/2"}, list(t, s, port.DeclaredQuery{OrderBy: []string{"id"}}))
	id := func(op query.Operator, v int64) []port.DeclaredFilter {
		return []port.DeclaredFilter{{Column: "id", Op: op, Values: []query.Value{query.Int(v)}}}
	}
	assert.Equal(t, []string{"7/3", "9/1"}, list(t, s, port.DeclaredQuery{Filters: id(query.OpEqual, 3)}), "a key")
	assert.Equal(t, []string{"5/2", "7/3", "9/1"}, list(t, s, port.DeclaredQuery{Filters: id(query.OpAtLeast, 0)}), "a range")
	for name, q := range map[string]port.DeclaredQuery{
		"order by any size":  {Table: "items", Limit: 1, OrderBy: []string{"note"}},
		"filter by any size": {Table: "items", Limit: 1, Filters: []port.DeclaredFilter{{Column: "data", Op: query.OpEqual, Values: []query.Value{query.Bytes([]byte{0})}}}},
		"unknown column":     {Table: "items", Limit: 1, OrderBy: []string{"nope"}},
		"unknown table":      {Table: "nope", Limit: 1},
	} {
		_, _, err := s.ListDeclaredRows(ctx, q)
		assert.ErrorIs(t, err, query.ErrInvalidSpec, name)
	}
	assert.Error(t, s.SaveDeclaredRow(ctx, &port.DeclaredRow{Table: "nope"}))
	assert.Error(t, s.ResetDeclaredTable(ctx, "nope"))

	require.NoError(t, s.ResetDeclaredTable(ctx, "items"))
	assert.Empty(t, list(t, s, port.DeclaredQuery{}))
	require.NoError(t, s.SaveDeclaredRow(ctx, first))
	assert.Equal(t, []string{"5/2"}, list(t, s, port.DeclaredQuery{}), "the table is written again")
}
