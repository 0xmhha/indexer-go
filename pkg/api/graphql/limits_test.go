package graphql

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/graphql-go/graphql/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/constants"
)

func cost(t *testing.T, query string, variables map[string]interface{}) (int, int) {
	t.Helper()
	doc, err := parser.Parse(parser.ParseParams{Source: query})
	require.NoError(t, err)
	return QueryCost(doc, variables)
}

func TestQueryCost(t *testing.T) {
	cases := []struct {
		name       string
		query      string
		variables  map[string]interface{}
		depth, cpx int
	}{
		{"scalar", `{ latestHeight }`, nil, 1, 1},
		{"page", `{ blocks(pagination: {limit: 100}) { totalCount nodes { number hash } } }`, nil, 3, 1 + 100*(1+1+2)},
		{"page from a variable", `query($p: PaginationInput) { blocks(pagination: $p) { nodes { number } } }`,
			map[string]interface{}{"p": map[string]interface{}{"limit": float64(50)}}, 3, 1 + 50*2},
		{"limit argument from a variable", `query($n: Int) { a: logs(limit: $n) { data } }`,
			map[string]interface{}{"n": float64(20)}, 2, 1 + 20},
		{"page size is capped", `{ blocks(pagination: {limit: 99999999999999999999}) { number } }`, nil, 2, 1 + maxListMultiplier},
		{"nested pages multiply", `{ blocks(pagination: {limit: 100}) { nodes { transactions(pagination: {limit: 100}) { nodes { hash } } } } }`,
			nil, 5, 1 + 100*(1+1+100*(1+1))},
		{"aliases add up", `{ a: latestHeight b: latestHeight c: latestHeight }`, nil, 1, 3},
		{"fragments", `{ block(number: 1) { ...F ... on Block { hash } } } fragment F on Block { number parent { number } }`,
			nil, 3, 1 + 1 + 2 + 1},
		{"fragment cycle", `{ block(number: 1) { ...A } } fragment A on Block { number ...B } fragment B on Block { hash ...A }`,
			nil, 2, 3},
		{"costliest operation", `query A { latestHeight } query B { block(number: 1) { number hash } }`, nil, 2, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, c := cost(t, tc.query, tc.variables)
			assert.Equal(t, tc.depth, d, "depth")
			assert.Equal(t, tc.cpx, c, "complexity")
		})
	}

	// Saturates instead of overflowing.
	q := `{ a` + strings.Repeat(`(pagination: {limit: 1000}) { a`, 8) + strings.Repeat(` }`, 8) + ` }`
	_, c := cost(t, q, nil)
	assert.Positive(t, c)

	// The default bounds admit the introspection query of GraphQL tools.
	d, c := cost(t, testutil.IntrospectionQuery, nil)
	assert.LessOrEqual(t, d, constants.DefaultGraphQLMaxDepth)
	assert.LessOrEqual(t, c, constants.DefaultGraphQLMaxComplexity)
}

// limitResponse posts query to a handler with limits and returns the
// decoded response.
func limitResponse(t *testing.T, h *Handler, req *http.Request) map[string]interface{} {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	var out map[string]interface{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
	return out
}

func errorCode(out map[string]interface{}) string {
	errs, _ := out["errors"].([]interface{})
	if len(errs) == 0 {
		return ""
	}
	e, _ := errs[0].(map[string]interface{})
	ext, _ := e["extensions"].(map[string]interface{})
	code, _ := ext["code"].(string)
	return code
}

func jsonRequest(t *testing.T, query string, variables map[string]interface{}) *http.Request {
	t.Helper()
	body, err := json.Marshal(map[string]interface{}{"query": query, "variables": variables})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	return req
}

// TestHandlerLimits: requests over a bound are refused with a coded error,
// whichever way the request is sent; requests within run as before.
func TestHandlerLimits(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxDepth: 4, MaxComplexity: 500}

	out := limitResponse(t, h, jsonRequest(t, `{ latestHeight }`, nil))
	assert.Empty(t, out["errors"])
	assert.Equal(t, map[string]interface{}{"latestHeight": "100"}, out["data"])

	deep := `{ block(number: 1) { transactions { nodes { block { number } } } } }`
	out = limitResponse(t, h, jsonRequest(t, deep, nil))
	assert.Equal(t, "QUERY_TOO_DEEP", errorCode(out))
	assert.Nil(t, out["data"])

	wide := `query($p: PaginationInput) { blocks(pagination: $p) { nodes { number hash } } }`
	out = limitResponse(t, h, jsonRequest(t, wide, map[string]interface{}{"p": map[string]interface{}{"limit": 300}}))
	assert.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
	out = limitResponse(t, h, jsonRequest(t, wide, map[string]interface{}{"p": map[string]interface{}{"limit": 10}}))
	assert.Empty(t, errorCode(out), "the same query with a small page runs")

	// application/graphql body, form body and query string.
	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(deep))
	req.Header.Set("Content-Type", "application/graphql")
	assert.Equal(t, "QUERY_TOO_DEEP", errorCode(limitResponse(t, h, req)))

	req = httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(url.Values{"query": {deep}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	assert.Equal(t, "QUERY_TOO_DEEP", errorCode(limitResponse(t, h, req)))

	req = httptest.NewRequest(http.MethodGet, "/graphql?"+url.Values{"query": {deep}}.Encode(), nil)
	assert.Equal(t, "QUERY_TOO_DEEP", errorCode(limitResponse(t, h, req)))

	// A syntax error is reported by the GraphQL handler as before.
	out = limitResponse(t, h, jsonRequest(t, `{ latestHeight `, nil))
	assert.NotEmpty(t, out["errors"])
	assert.Empty(t, errorCode(out))
}

func TestExecutionCallRangeCostIncludesDefaultsAndCoverage(t *testing.T) {
	_, implicit := cost(t, `{executionCalls(address:"0x01",fromBlock:"0",toBlock:"127"){calls{ordinal} coverage{height}}}`, nil)
	_, explicit := cost(t, `{executionCalls(address:"0x01",fromBlock:"0",toBlock:"127",limit:50){calls{ordinal} coverage{height}}}`, nil)
	_, one := cost(t, `{executionCalls(address:"0x01",fromBlock:"0",toBlock:"127",limit:1){calls{ordinal} coverage{height}}}`, nil)
	require.Equal(t, explicit, implicit, "omitted limit still executes the default page")
	require.GreaterOrEqual(t, one, 1+128*4, "coverage can contain 128 heights even with one call")
}

// fragmentBomb builds levels fragments where each spreads the next twice;
// the last selects one field. Walking it without memoization visits
// 2^levels selections.
func fragmentBomb(levels int) string {
	var b strings.Builder
	b.WriteString(`{ block(number: 1) { ...F0 } }`)
	for i := 0; i < levels; i++ {
		fmt.Fprintf(&b, ` fragment F%d on Block { ...F%d ...F%d }`, i, i+1, i+1)
	}
	fmt.Fprintf(&b, ` fragment F%d on Block { number }`, levels)
	return b.String()
}

// within runs fn and fails when it does not return in d. The walker keeps
// running in its goroutine after a timeout, so the failure is reported
// without waiting for it.
func within(t *testing.T, d time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("not finished within %v", d)
	}
}

func TestQueryCostFragmentDAGIsLinear(t *testing.T) {
	doc, err := parser.Parse(parser.ParseParams{Source: fragmentBomb(30)})
	require.NoError(t, err)
	var complexity int
	within(t, 50*time.Millisecond, func() { _, complexity = QueryCost(doc, nil) })
	assert.Equal(t, 1+1<<30, complexity, "block plus 2^30 leaf selections")
}

// naiveCost is the unmemoized reference: every spread is expanded again.
func naiveCost(fragments map[string]*ast.FragmentDefinition, set *ast.SelectionSet) (depth, complexity int) {
	if set == nil {
		return 0, 0
	}
	for _, sel := range set.Selections {
		var d, n int
		switch s := sel.(type) {
		case *ast.Field:
			d, n = naiveCost(fragments, s.SelectionSet)
			d++
			n = 1 + n
		case *ast.InlineFragment:
			d, n = naiveCost(fragments, s.SelectionSet)
		case *ast.FragmentSpread:
			d, n = naiveCost(fragments, fragments[s.Name.Value].SelectionSet)
		}
		depth = max(depth, d)
		complexity += n
	}
	return depth, complexity
}

func TestQueryCostFragmentMemoMatchesNaive(t *testing.T) {
	doc, err := parser.Parse(parser.ParseParams{Source: fragmentBomb(6) +
		` query Q { block(number: 1) { number ...F3 parent { ...F5 hash } } }`})
	require.NoError(t, err)
	fragments := map[string]*ast.FragmentDefinition{}
	for _, def := range doc.Definitions {
		if f, ok := def.(*ast.FragmentDefinition); ok {
			fragments[f.Name.Value] = f
		}
	}
	var wantD, wantC int
	for _, def := range doc.Definitions {
		if op, ok := def.(*ast.OperationDefinition); ok {
			d, c := naiveCost(fragments, op.SelectionSet)
			wantD, wantC = max(wantD, d), max(wantC, c)
		}
	}
	d, c := QueryCost(doc, nil)
	assert.Equal(t, wantD, d)
	assert.Equal(t, wantC, c)
}

func TestHandlerRejectsFragmentBombQuickly(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxDepth: 100, MaxComplexity: 5000}
	var out map[string]interface{}
	within(t, 200*time.Millisecond, func() { out = limitResponse(t, h, jsonRequest(t, fragmentBomb(30), nil)) })
	assert.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
}

func schemaCost(t *testing.T, h *Handler, query string, variables map[string]interface{}) (int, int) {
	t.Helper()
	doc, err := parser.Parse(parser.ParseParams{Source: query})
	require.NoError(t, err)
	return QueryCostForSchema(&h.schema.schema, doc, variables)
}

func TestQueryCostDefaultPageSize(t *testing.T) {
	h := newTestHandler(t)
	d, c := schemaCost(t, h, `{ blocks { nodes { number } } }`, nil)
	assert.Equal(t, 3, d)
	assert.Equal(t, 1+constants.DefaultPaginationLimit*(1+1), c, "an omitted limit costs the resolver's default page")

	_, explicit := schemaCost(t, h, `{ blocks(pagination: {limit: 10}) { nodes { number } } }`, nil)
	assert.Equal(t, explicit, c)

	_, offsetOnly := schemaCost(t, h, `{ blocks(pagination: {offset: 5}) { nodes { number } } }`, nil)
	assert.Equal(t, c, offsetOnly, "a pagination without a limit uses the default too")

	// Fields whose resolver default differs from the general one.
	_, reorgs := schemaCost(t, h, `{ reorgs { height } }`, nil)
	assert.Equal(t, 1+pageDefaults["reorgs"]*1, reorgs)

	// An explicit limit still wins, and a request without paging is unchanged.
	_, one := schemaCost(t, h, `{ blocks(pagination: {limit: 1}) { nodes { number } } }`, nil)
	assert.Equal(t, 1+1*2, one)
	_, scalar := schemaCost(t, h, `{ latestHeight }`, nil)
	assert.Equal(t, 1, scalar)

	// QueryCost itself is untouched: it does not know the schema.
	_, plain := cost(t, `{ blocks { nodes { number } } }`, nil)
	assert.Equal(t, 1+1*2, plain)
}

func TestQueryCostDefaultPageSizeThroughFragments(t *testing.T) {
	h := newTestHandler(t)
	_, direct := schemaCost(t, h, `{ blocks { nodes { number hash } } }`, nil)
	_, viaFragment := schemaCost(t, h, `{ ...Q } fragment Q on Query { blocks { ...N } } fragment N on BlockConnection { nodes { number hash } }`, nil)
	_, viaInline := schemaCost(t, h, `{ ... on Query { blocks { ... on BlockConnection { nodes { number hash } } } } }`, nil)
	assert.Equal(t, direct, viaFragment)
	assert.Equal(t, direct, viaInline)
}

func TestQueryCostUnknownTypeKeepsMultiplierOne(t *testing.T) {
	h := newTestHandler(t)
	// A field the schema does not define cannot be typed: multiplier 1, as before.
	_, c := schemaCost(t, h, `{ notAField { nodes { number } } }`, nil)
	assert.Equal(t, 1+1*2, c)
	_, c = schemaCost(t, h, `{ ... on NoSuchType { blocks { nodes { number } } } }`, nil)
	assert.Equal(t, 1+1*2, c)
}

func TestHandlerRejectsOmittedLimitAliasFlood(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxDepth: 15, MaxComplexity: 5000}
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, " a%d: transactions { nodes { hash from to value gas nonce } }", i)
	}
	b.WriteString(" }")
	query := b.String()

	_, withDefault := schemaCost(t, h, query, nil)
	_, withoutDefault := cost(t, query, nil)
	require.Greater(t, withDefault, 5000, "the default page must push the flood over the limit")
	require.LessOrEqual(t, withoutDefault, 5000, "and the old estimate must have let it through")

	out := limitResponse(t, h, jsonRequest(t, query, nil))
	assert.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
}

// zeroLimitFlood is 100 aliases of the same page field, each with the given
// pagination argument; the selection is chosen so that the default page size
// pushes the total over the limit while a page of 1 row stays under it.
func zeroLimitFlood(field, args, selection string) string {
	var b strings.Builder
	b.WriteString("{")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, " a%d: %s%s { %s }", i, field, args, selection)
	}
	b.WriteString(" }")
	return b.String()
}

// TestQueryCostNonPositiveLimitCostsTheDefaultPage: resolvers read a limit of
// 0 or less as "not given" (or as "all"), so the cost may not read it as 1 row.
func TestQueryCostNonPositiveLimitCostsTheDefaultPage(t *testing.T) {
	h := newTestHandler(t)
	_, omitted := schemaCost(t, h, `{ blocks { nodes { number } } }`, nil)
	for name, q := range map[string]string{
		"pagination limit 0":  `{ blocks(pagination: {limit: 0}) { nodes { number } } }`,
		"pagination limit -5": `{ blocks(pagination: {limit: -5}) { nodes { number } } }`,
	} {
		_, c := schemaCost(t, h, q, nil)
		assert.Equal(t, omitted, c, name)
	}
	_, reorgs := schemaCost(t, h, `{ reorgs { height } }`, nil)
	_, reorgsZero := schemaCost(t, h, `{ reorgs(limit: 0) { height } }`, nil)
	assert.Equal(t, reorgs, reorgsZero, "limit argument 0")
	_, viaVariable := schemaCost(t, h, `query($p: PaginationInput) { blocks(pagination: $p) { nodes { number } } }`,
		map[string]interface{}{"p": map[string]interface{}{"limit": float64(0)}})
	assert.Equal(t, omitted, viaVariable, "limit 0 through a variable")
	// A limit of 1 is still 1.
	_, one := schemaCost(t, h, `{ blocks(pagination: {limit: 1}) { nodes { number } } }`, nil)
	assert.Equal(t, 1+1*2, one)
}

func TestHandlerRejectsZeroLimitAliasFlood(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxDepth: 15, MaxComplexity: 5000}
	query := zeroLimitFlood("transactions", "(pagination: {limit: 0})", "nodes { hash from to value gas nonce }")
	out := limitResponse(t, h, jsonRequest(t, query, nil))
	assert.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
}

// pageFieldSource says how a page field's default is known to the test.
type pageFieldSource int

const (
	// observed: the field is run without a limit against a recording store and
	// the page the store receives is compared with defaultPageSize.
	observed pageFieldSource = iota
	// generic: the resolver reads its page with parsePaginationParams (or a
	// limit that defaults to constants.DefaultPaginationLimit), whose default is
	// compared with defaultListMultiplier once.
	generic
	// declared: the schema argument carries the default (DefaultValue).
	declared
	// shared: the resolver uses the same constant as pageDefaults and needs a
	// service the test schema does not have, so nothing is observed.
	shared
)

// pageFields lists every page field of the Query type with how its default is
// checked. A new page field fails TestPageDefaultsMatchResolvers until it is
// listed here.
var pageFields = map[string]pageFieldSource{
	"tokens": observed, "tokenHolders": observed, "searchTokens": observed, "reorgs": observed,
	"dynamicContractEvents": shared,
	"executionCalls":        declared,
	"balanceHistory":        generic, "blocks": generic, "blocksByTimeRange": observed, "bundlers": generic,
	"contracts": generic, "contractsByCreator": generic,
	"erc20TransfersByAddress": generic, "erc20TransfersByToken": generic,
	"erc721TransfersByAddress": generic, "erc721TransfersByToken": generic,
	"factories": generic, "installedModules": generic, "internalTransactionsByAddress": generic,
	"listModuleStats": generic, "logs": generic, "nftsByOwner": generic, "paymasters": generic,
	"recentSetCodeTransactions": observed, "search": observed,
	"setCodeAuthorizationsByAuthority": generic, "setCodeAuthorizationsByTarget": generic,
	"smartAccounts": generic, "topAddressesByGasUsed": observed, "topAddressesByTxCount": observed,
	"topMiners": observed, "transactions": generic, "transactionsByAddress": generic,
	"transactionsByAddressFiltered": generic, "userOperations": generic, "userOperationsBySender": generic,
}

// observedPage runs field with the given limit argument text ("" omits it) and
// returns the page limit the store received.
func observedPage(t *testing.T, field, limit string) int {
	t.Helper()
	h, rec := tokenHandler(t)
	pagination, arg := "", ""
	if limit != "" {
		pagination, arg = "(pagination: {limit: "+limit+"})", "limit: "+limit
	}
	switch field {
	case "tokens":
		run(t, h, `{ tokens`+pagination+` { nodes { address } } }`)
	case "tokenHolders":
		pg := ""
		if limit != "" {
			pg = ", pagination: {limit: " + limit + "}"
		}
		run(t, h, `{ tokenHolders(token: "0x01"`+pg+`) { nodes { holderAddress } } }`)
	case "searchTokens":
		a := ""
		if arg != "" {
			a = ", " + arg
		}
		run(t, h, `{ searchTokens(query: "usd"`+a+`) { address } }`)
		require.Len(t, rec.limits, 1)
		return rec.limits[0]
	case "reorgs":
		a := ""
		if arg != "" {
			a = "(" + arg + ")"
		}
		run(t, h, `{ reorgs`+a+` { depth } }`)
		require.Len(t, rec.reorgPages, 1)
		return rec.reorgPages[0].Limit
	default:
		q, ok := genericQueries[field]
		if !ok {
			t.Fatalf("no recorder for %s", field)
		}
		run(t, h, q(limit))
		require.Len(t, rec.seen[field], 1, field)
		return rec.seen[field][0]
	}
	require.Len(t, rec.pages, 1)
	return rec.pages[0].Limit
}

// limitArg is ", limit: N" or "" for the fields with a limit argument.
func limitArg(limit string) string {
	if limit == "" {
		return ""
	}
	return ", limit: " + limit
}

// pageArg is "pagination: {limit: N}" or "" for the fields with a pagination argument.
func pageArg(limit string) string {
	if limit == "" {
		return ""
	}
	return ", pagination: {limit: " + limit + "}"
}

// genericQueries are the generic page fields whose store call is recorded: the
// five fields with a limit argument and two with a pagination argument. The
// others read their page through the same parsePaginationParams.
var genericQueries = map[string]func(limit string) string{
	"topMiners": func(l string) string { return `{ topMiners(fromBlock: "0"` + limitArg(l) + `) { address } }` },
	"topAddressesByGasUsed": func(l string) string {
		return `{ topAddressesByGasUsed(fromBlock: "0", toBlock: "9"` + limitArg(l) + `) { address } }`
	},
	"topAddressesByTxCount": func(l string) string {
		return `{ topAddressesByTxCount(fromBlock: "0", toBlock: "9"` + limitArg(l) + `) { address } }`
	},
	"recentSetCodeTransactions": func(l string) string {
		if l == "" {
			return `{ recentSetCodeTransactions { hash } }`
		}
		return `{ recentSetCodeTransactions(limit: ` + l + `) { hash } }`
	},
	"search": func(l string) string { return `{ search(query: "x"` + limitArg(l) + `) { type } }` },
	"blocksByTimeRange": func(l string) string {
		return `{ blocksByTimeRange(fromTime: "0", toTime: "9"` + pageArg(l) + `) { nodes { number } } }`
	},
	"balanceHistory": func(l string) string {
		return `{ balanceHistory(address: "0x01", fromBlock: "0", toBlock: "9"` + pageArg(l) + `) { nodes { blockNumber } } }`
	},
}

// TestPageDefaultsMatchResolvers compares what each resolver does with what the
// cost assumes. A resolver whose default changes, or a new page field, fails it.
func TestPageDefaultsMatchResolvers(t *testing.T) {
	h := newTestHandler(t)

	// Every page field of the schema is listed.
	var inSchema []string
	for name, f := range h.schema.schema.QueryType().Fields() {
		for _, a := range f.Args {
			if a.PrivateName == "limit" || a.PrivateName == "first" || a.PrivateName == "pagination" {
				inSchema = append(inSchema, name)
				break
			}
		}
	}
	for _, name := range inSchema {
		_, ok := pageFields[name]
		assert.True(t, ok, "page field %q is not in pageFields: check its resolver's default and list it", name)
	}

	// Subscription fields are not charged by the cost (they run on the WebSocket
	// path, not through checkDocumentLimits) and their limit is not a page: it
	// bounds a live filter. Each one is listed with that reason.
	notApplicable := map[string]string{
		"newPendingTransactions": "subscription; limit caps a live stream, not a page read from a store",
	}
	if sub := h.schema.schema.SubscriptionType(); sub != nil {
		for name, f := range sub.Fields() {
			for _, a := range f.Args {
				if a.PrivateName == "limit" || a.PrivateName == "first" || a.PrivateName == "pagination" {
					_, ok := notApplicable[name]
					assert.True(t, ok, "subscription page field %q is not listed as not applicable", name)
					break
				}
			}
		}
	}

	assert.Equal(t, defaultListMultiplier, parsePaginationParams(graphql.ResolveParams{}, 0).Limit, "parsePaginationParams default")

	for name, kind := range pageFields {
		t.Run(name, func(t *testing.T) {
			def := h.schema.schema.QueryType().Fields()[name]
			switch kind {
			case observed:
				want := defaultPageSize(name, def)
				assert.Equal(t, want, observedPage(t, name, ""), "rows the resolver asks the store for, without a limit")
				assert.Equal(t, want, observedPage(t, name, "0"), "rows it asks for with a limit of 0, which the cost reads as the default")
			case generic:
				require.NotNil(t, def, "a generic field is in the schema")
				assert.Equal(t, defaultListMultiplier, defaultPageSize(name, def))
			case declared:
				require.NotNil(t, def)
				assert.NotEqual(t, defaultListMultiplier, defaultPageSize(name, def), "the schema's own default is used")
			case shared:
				assert.Equal(t, dynamicContractEventsDefaultLimit, pageDefaults[name])
			}
		})
	}
}

func TestQueryCostTokenListsUseTheirDefault(t *testing.T) {
	h := newTestHandler(t)
	_, tokens := schemaCost(t, h, `{ tokens { nodes { address } } }`, nil)
	assert.Equal(t, 1+tokenListDefaultLimit*2, tokens)
	_, holders := schemaCost(t, h, `{ tokenHolders(token: "0x01") { nodes { holderAddress } } }`, nil)
	assert.Equal(t, 1+tokenListDefaultLimit*2, holders)
}

// TestQueryCostUsesVariableDefaults: graphql-go applies the default of an
// operation variable the request omits, so the cost must read it too.
func TestQueryCostUsesVariableDefaults(t *testing.T) {
	h := newTestHandler(t)
	const sel = "nodes { hash from to value gas nonce }"
	withDefault := `query Q($p: PaginationInput = {limit: 100}) { transactions(pagination: $p) { ` + sel + ` } }`
	plain := `query Q($p: PaginationInput) { transactions(pagination: $p) { ` + sel + ` } }`
	sent := map[string]interface{}{"p": map[string]interface{}{"limit": float64(100)}}

	_, omitted := schemaCost(t, h, withDefault, nil)
	_, given := schemaCost(t, h, plain, sent)
	assert.Equal(t, given, omitted, "an omitted variable costs what its default would")
	_, nullValue := schemaCost(t, h, withDefault, map[string]interface{}{"p": nil})
	assert.Equal(t, given, nullValue, "a null variable takes the default too")

	// A variable the request sends wins over the default.
	_, overridden := schemaCost(t, h, withDefault, map[string]interface{}{"p": map[string]interface{}{"limit": float64(1)}})
	_, one := schemaCost(t, h, plain, map[string]interface{}{"p": map[string]interface{}{"limit": float64(1)}})
	assert.Equal(t, one, overridden)

	// A scalar default of a limit argument.
	_, scalarDefault := schemaCost(t, h, `query($l: Int = 50) { reorgs(limit: $l) { height } }`, nil)
	_, scalarGiven := schemaCost(t, h, `query($l: Int) { reorgs(limit: $l) { height } }`, map[string]interface{}{"l": float64(50)})
	assert.Equal(t, scalarGiven, scalarDefault)
}

func TestHandlerRejectsVariableDefaultAliasFlood(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxDepth: 15, MaxComplexity: 5000}
	var b strings.Builder
	b.WriteString("query Q($p: PaginationInput = {limit: 100}) {")
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&b, " a%d: transactions(pagination: $p) { nodes { hash from to value gas nonce } }", i)
	}
	b.WriteString(" }")
	query := b.String()
	// Without the default the variable is unset and every alias costs the default page.
	_, ignoringDefault := schemaCost(t, h, strings.Replace(query, " = {limit: 100}", "", 1), nil)
	require.LessOrEqual(t, ignoringDefault, 5000, "ignoring the default let this through")
	_, withDefault := schemaCost(t, h, query, nil)
	require.Greater(t, withDefault, 5000)
	out := limitResponse(t, h, jsonRequest(t, query, nil))
	assert.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
}

// TestQueryCostReadsNumbersLikeTheExecutor: graphql-go's Int accepts a number
// sent as a string ("1000"), a bool and "1e3", and the resolver then reads the
// integer. The cost must read the same value, or a string bypasses it.
func TestQueryCostReadsNumbersLikeTheExecutor(t *testing.T) {
	h := newTestHandler(t)
	cases := []struct {
		name, query, field string
		num, str           map[string]interface{}
	}{
		{"reorgs limit", `query($l: Int) { reorgs(limit: $l) { depth } }`, "l", nil, nil},
		{"searchTokens limit", `query($l: Int) { searchTokens(query: "u", limit: $l) { address } }`, "l", nil, nil},
		{"tokens pagination", `query($p: PaginationInput) { tokens(pagination: $p) { nodes { address } } }`, "p", nil, nil},
		{"transactions pagination", `query($p: PaginationInput) { transactions(pagination: $p) { nodes { hash from to value gas nonce } } }`, "p", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrap := func(v interface{}) map[string]interface{} {
				if tc.field == "p" {
					return map[string]interface{}{"p": map[string]interface{}{"limit": v}}
				}
				return map[string]interface{}{"l": v}
			}
			_, numeric := schemaCost(t, h, tc.query, wrap(float64(100)))
			for _, s := range []interface{}{"100", "1e2"} {
				_, got := schemaCost(t, h, tc.query, wrap(s))
				assert.Equal(t, numeric, got, "limit %q", s)
			}
			_, big := schemaCost(t, h, tc.query, wrap(float64(1000)))
			_, bigStr := schemaCost(t, h, tc.query, wrap("1000"))
			assert.Equal(t, big, bigStr, "limit \"1000\"")
		})
	}
}

func TestQueryCostReadsStringDefaultInObject(t *testing.T) {
	h := newTestHandler(t)
	q := func(def string) string {
		return `query Q($p: PaginationInput = {limit: ` + def + `}) { transactions(pagination: $p) { nodes { hash from to value gas nonce } } }`
	}
	_, num := schemaCost(t, h, q("100"), nil)
	_, str := schemaCost(t, h, q(`"100"`), nil)
	assert.Equal(t, num, str)
}

func TestHandlerRejectsStringLimitAliasFlood(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxDepth: 15, MaxComplexity: 5000}
	var b strings.Builder
	b.WriteString("query Q($p: PaginationInput) {")
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&b, " a%d: transactions(pagination: $p) { nodes { hash from to value gas nonce } }", i)
	}
	b.WriteString(" }")
	vars := map[string]interface{}{"p": map[string]interface{}{"limit": "100"}}
	out := limitResponse(t, h, jsonRequest(t, b.String(), vars))
	assert.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))

	var c strings.Builder
	c.WriteString("query($l: Int) {")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&c, " a%d: reorgs(limit: $l) { depth }", i)
	}
	c.WriteString(" }")
	out = limitResponse(t, h, jsonRequest(t, c.String(), map[string]interface{}{"l": "1000"}))
	assert.Equal(t, "QUERY_TOO_COMPLEX", errorCode(out))
}
