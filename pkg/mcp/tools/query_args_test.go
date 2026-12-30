package tools

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// A column of an unknown kind and an opaque one are not published, nor a key
// or a join that needs one.
func TestPublishLeavesOutWhatCannotBeRead(t *testing.T) {
	const unknown = query.Kind(99)
	p := publish([]query.Table{
		{Name: "a", UniqueKeys: [][]string{{"id"}, {"note"}}, Columns: []query.Column{
			{Name: "id", Kind: query.KindBigint}, {Name: "note", Kind: unknown}, {Name: "data", Kind: query.KindBytes, Opaque: true}}},
		{Name: "b", UniqueKeys: [][]string{{"note"}}, Columns: []query.Column{{Name: "note", Kind: unknown}}},
	}, []query.Join{
		{Name: "by_note", Left: "a", Right: "a", On: []query.ColumnPair{{Left: "note", Right: "note"}}},
		{Name: "to_b", Left: "a", Right: "b", On: []query.ColumnPair{{Left: "id", Right: "note"}}},
	})
	require.Len(t, p.tables, 1)
	assert.Equal(t, []query.Column{{Name: "id", Kind: query.KindBigint}}, p.tables[0].Columns)
	assert.Equal(t, [][]string{{"id"}}, p.tables[0].UniqueKeys)
	assert.Empty(t, p.joins)
	_, err := columnValue(unknown, "x")
	assert.Error(t, err)
}

// Whatever the arguments are, they are refused with a short printable text or
// make a query the catalog accepts.
func FuzzQueryArguments(f *testing.F) {
	catalog, err := query.CoreCatalog()
	require.NoError(f, err)
	arguments := queryArguments{catalog: catalog, view: publish(catalog.Tables(), catalog.Joins())}
	f.Add(`{` + logList + `}`)
	f.Add(`{"from":"address_transactions","select":[{"table":"address_transactions","column":"tx_hash"}],` +
		`"order_by":[{"column":{"table":"address_transactions","column":"id"},"descending":true}],"limit":100,"cursor":"AQ"}`)
	f.Add(`{` + logList + `,"joins":["log_transaction","transaction_receipt"],"filters":[{"column":` +
		`{"table":"transactions","column":"value"},"op":"in","values":["-1","0"]}],"any_of":[{"column":` +
		`{"table":"logs","column":"topic0"},"op":"is_null"}]}`)
	f.Add(`{"from":1,"select":{},"order_by":null}`)
	f.Fuzz(func(t *testing.T, raw string) {
		if !json.Valid([]byte(raw)) || !strings.HasPrefix(strings.TrimSpace(raw), "{") {
			return // the server passes objects only
		}
		request, err := arguments.read(json.RawMessage(raw))
		if err != nil {
			assert.ErrorIs(t, err, mcp.ErrInvalidArguments)
			assert.LessOrEqual(t, len(err.Error()), 400)
			assert.Equal(t, -1, strings.IndexFunc(err.Error(), func(r rune) bool { return !unicode.IsPrint(r) }), "%q", err)
			return
		}
		assert.LessOrEqual(t, request.spec.Limit, maxQueryRows)
		_, err = catalog.Compile(request.spec)
		assert.NoError(t, err)
		for _, ref := range request.used {
			c, ok := arguments.view.column(ref)
			assert.True(t, ok && !c.Opaque, "%v", ref)
		}
	})
}
