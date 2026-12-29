package graphql

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/graphql-go/graphql/language/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestQueryCostOffset: a page with an offset costs ceil(offset/50) more, once
// per occurrence of its field, multiplied by the rows of the lists around it.
func TestQueryCostOffset(t *testing.T) {
	// base is the cost of `logs(pagination: {limit: 1, ...}) { data }`.
	const base = 2
	obj := func(offset interface{}, after string) map[string]interface{} {
		m := map[string]interface{}{"limit": float64(1), "offset": offset}
		if after != "" {
			m["after"] = after
		}
		return map[string]interface{}{"p": m}
	}
	const byObject = `query($p: PaginationInput) { logs(pagination: $p) { data } }`
	const byNumber = `query($o: Int) { logs(pagination: {limit: 1, offset: $o}) { data } }`
	cursorPage := func(after string) string {
		return `{ transactionsByAddress(pagination: {limit: 1, offset: 100, after: ` + after + `}) { data } }`
	}
	cases := []struct {
		name      string
		query     string
		variables map[string]interface{}
		want      int
	}{
		{"no offset", `{ logs(pagination: {limit: 1}) { data } }`, nil, base},
		{"zero", `{ logs(pagination: {limit: 1, offset: 0}) { data } }`, nil, base},
		{"negative", `{ logs(pagination: {limit: 1, offset: -100}) { data } }`, nil, base},
		{"one item", `{ logs(pagination: {limit: 1, offset: 1}) { data } }`, nil, base + 1},
		{"full step", `{ logs(pagination: {limit: 1, offset: 50}) { data } }`, nil, base + 1},
		{"over a step", `{ logs(pagination: {limit: 1, offset: 51}) { data } }`, nil, base + 2},
		{"not clamped to the page cap", `{ logs(pagination: {limit: 1, offset: 10000}) { data } }`, nil, base + 200},
		{"variable", byNumber, map[string]interface{}{"o": float64(10000)}, base + 200},
		{"variable sent as a string", byNumber, map[string]interface{}{"o": "10000"}, base + 200},
		{"variable default", `query($o: Int = 500) { logs(pagination: {limit: 1, offset: $o}) { data } }`, nil, base + 10},
		{"object variable", byObject, obj(float64(10000), ""), base + 200},
		{"object default", `query($p: PaginationInput = {limit: 1, offset: 100}) { logs(pagination: $p) { data } }`, nil, base + 2},
		{"offset argument", `{ reorgs(limit: 1, offset: 100) { data } }`, nil, base + 2},
		{"filter offset", `{ notifications(filter: {offset: 100}) { data } }`, nil, 2 + 2},
		{"aliases", `{ a: logs(pagination: {limit: 1, offset: 100}) { data } b: logs(pagination: {limit: 1, offset: 100}) { data } }`, nil, 2 * (base + 2)},
		{"nested in a page", `{ blocksByTimeRange(pagination: {limit: 10}) { logs(pagination: {limit: 1, offset: 100}) { data } } }`, nil, 1 + 10*(base+2)},
		{"own page does not multiply it", `{ logs(pagination: {limit: 100, offset: 100}) { data } }`, nil, 1 + 100 + 2},
		{"fragment", `{ ...F ...F } fragment F on Query { logs(pagination: {limit: 1, offset: 100}) { data } }`, nil, 2 * (base + 2)},
		{"saturates", `{ a: logs(pagination: {limit: 1, offset: 99999999999999999999}) { data } b: logs(pagination: {limit: 1, offset: 100}) { data } }`, nil, math.MaxInt32},
		{"saturates from a variable", byNumber, map[string]interface{}{"o": 1e300}, math.MaxInt32},
		{"block numbers are computed, not skipped", `{ blocks(pagination: {limit: 1, offset: 10000}) { data } }`, nil, base},
		{"cursor", cursorPage(`"c"`), nil, base},
		{"cursor in an object variable", `query($p: PaginationInput) { transactionsByAddress(pagination: $p) { data } }`, obj(float64(100), "c"), base},
		{"cursor variable", `query($a: String) { transactionsByAddress(pagination: {limit: 1, offset: 100, after: $a}) { data } }`,
			map[string]interface{}{"a": "c"}, base},
		{"empty cursor", cursorPage(`""`), nil, base + 2},
		{"cursor variable not sent", `query($a: String) { transactionsByAddress(pagination: {limit: 1, offset: 100, after: $a}) { data } }`, nil, base + 2},
		{"a list that ignores the cursor", `{ transactions(pagination: {limit: 1, offset: 100, after: "c"}) { data } }`, nil, base + 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, got := cost(t, tc.query, tc.variables)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestPaginatedFieldsAreClassified: every query of the core schema that takes
// a pagination argument either continues from the cursor or is charged for its
// offset, so a new list is placed in one of the two on purpose.
func TestPaginatedFieldsAreClassified(t *testing.T) {
	charged := []string{"blocks", "transactions", "dynamicContractEvents"}
	h := newTestHandler(t)
	for name, field := range h.schema.schema.QueryType().Fields() {
		for _, arg := range field.Args {
			if arg.PrivateName == "pagination" {
				assert.NotEqual(t, cursorLists[name], slices.Contains(charged, name), "classify %s", name)
			}
		}
	}
}

// TestHandlerOffsetCost: offsets count toward max_complexity, and an offset
// over max_offset is answered as before.
func TestHandlerOffsetCost(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxComplexity: 500, MaxOffset: 10000}
	const query = `query($o: Int) { logs(pagination: {limit: 1, offset: $o}) { nodes { data } } }`
	run := func(q string, offset int) map[string]interface{} {
		return limitResponse(t, h, jsonRequest(t, q, map[string]interface{}{"o": offset}))
	}

	assert.Empty(t, errorCode(run(query, 1000)))

	two := `query($o: Int) { a: logs(pagination: {limit: 1, offset: $o}) { totalCount }
		b: logs(pagination: {limit: 1, offset: $o}) { totalCount } c: logs(pagination: {limit: 1, offset: $o}) { totalCount } }`
	out := run(two, 10000)
	require.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
	assert.Nil(t, out["data"])
	ext := out["errors"].([]interface{})[0].(map[string]interface{})["extensions"]
	assert.Equal(t, map[string]interface{}{"code": "QUERY_TOO_COMPLEX", "complexity": float64(3 * (2 + 200)), "limit": float64(500)}, ext)

	// An offset over max_offset is refused for that, however much it would cost.
	assert.Equal(t, "OFFSET_TOO_LARGE", errorCode(run(query, 10001)))
	assert.Equal(t, "OFFSET_TOO_LARGE", errorCode(run(query, math.MaxInt32)))

	// A request too complex without its offsets is answered for that first.
	wide := `query($o: Int) { logs(pagination: {limit: 1000, offset: $o}) { nodes { data } } }`
	out = run(wide, 10001)
	require.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
	ext = out["errors"].([]interface{})[0].(map[string]interface{})["extensions"]
	assert.Equal(t, float64(1+1000*2), ext.(map[string]interface{})["complexity"])
}

// TestVariableValuesAreReadOnce: what a variable gives is read once per
// request, however many fields and operations use it, and no offset is read
// for a request that is too complex without them.
func TestVariableValuesAreReadOnce(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxComplexity: 1_000_000, MaxOffset: 10000}
	rows := make([]interface{}, 100)
	for i := range rows {
		rows[i] = map[string]interface{}{"offset": float64(1)}
	}
	variables := map[string]interface{}{
		"p":    map[string]interface{}{"limit": "1", "offset": float64(100), "rows": rows},
		"o":    "100",
		"l":    "1",
		"more": rows,
	}
	reads := func(operations, fields int) int {
		var q strings.Builder
		for op := range operations {
			fmt.Fprintf(&q, "query Q%d($p: PaginationInput, $o: Int, $l: Int, $d: PaginationInput = {offset: 1}) {", op)
			for f := range fields {
				fmt.Fprintf(&q, " a%d: logs(pagination: $p) { totalCount } b%d: reorgs(limit: $l, offset: $o) { totalCount } c%d: logs(pagination: $d) { totalCount }", f, f, f)
			}
			q.WriteString(" }")
		}
		doc, err := parser.Parse(parser.ParseParams{Source: q.String()})
		require.NoError(t, err)
		r := newRequestVariables(variables)
		require.Nil(t, h.checkLimits(doc, r))
		return r.reads
	}

	one := reads(1, 1)
	require.Positive(t, one)
	assert.Equal(t, one, reads(1, 200), "more fields")
	// Only the default of an operation is its own.
	assert.Equal(t, reads(2, 1)-one, (reads(11, 1)-one)/10, "more operations")
	assert.Less(t, reads(2, 1)-one, 10, "another operation reads its default only")

	h.limits.MaxComplexity = 10
	doc, err := parser.Parse(parser.ParseParams{Source: `query($o: Int) { reorgs(limit: 100, offset: $o) { totalCount } }`})
	require.NoError(t, err)
	r := newRequestVariables(map[string]interface{}{"o": float64(20000)})
	refused := h.checkLimits(doc, r)
	require.NotNil(t, refused)
	assert.Equal(t, "QUERY_TOO_COMPLEX", refused.Extensions["code"])
	assert.Zero(t, r.reads)
}

// TestCursorListsStayExempt names every list that continues from a cursor,
// those of the extensions too, which this package's schema does not serve.
func TestCursorListsStayExempt(t *testing.T) {
	for _, name := range strings.Fields(`balanceHistory blocksByTimeRange bundlers contracts contractsByCreator
		erc20TransfersByAddress erc20TransfersByToken erc721TransfersByAddress erc721TransfersByToken factories
		installedModules internalTransactionsByAddress listModuleStats nftsByOwner paymasters
		setCodeAuthorizationsByAuthority setCodeAuthorizationsByTarget smartAccounts tokenHolders tokens
		transactionsByAddress transactionsByAddressFiltered userOperations userOperationsBySender
		chainActivity dexCandles dexLiquidityChanges dexMarkets dexOrders dexTrades dexTradesByTrader dexVolume
		records tokenTransferVolume logs`) {
		_, got := cost(t, `{ `+name+`(pagination: {limit: 1, offset: 100, after: "c"}) { data } }`, nil)
		assert.Equal(t, 2, got, name)
	}
}

// TestCursorIsPaginationAfter: only pagination.after is a cursor, whatever
// else the field is given.
func TestCursorIsPaginationAfter(t *testing.T) {
	variables := map[string]interface{}{
		"a": "x", "l": float64(1), "o": float64(100),
		"number": map[string]interface{}{"limit": float64(1), "offset": float64(100), "after": float64(5)},
	}
	for name, tc := range map[string]struct {
		arguments string
		want      int
	}{
		"other variable arguments":       {`address: $a, pagination: {limit: 1, offset: 100, after: "c"}`, 2},
		"other fields before after":      {`pagination: {limit: $l, offset: $o, after: "c"}`, 2},
		"after of another argument":      {`filter: {after: "c"}, pagination: {limit: 1, offset: 100}`, 4},
		"another field of pagination":    {`pagination: {limit: 1, offset: 100, before: "c"}`, 4},
		"a cursor that is not a string":  {`pagination: $number`, 4},
		"a number written as the cursor": {`pagination: {limit: 1, offset: 100, after: 5}`, 4},
	} {
		_, got := cost(t, `{ transactionsByAddress(`+tc.arguments+`) { data } }`, variables)
		assert.Equal(t, tc.want, got, name)
	}
}
