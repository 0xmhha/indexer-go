package graphql

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testMaxOffset = 10000

func offsetHandler(t *testing.T) *Handler {
	t.Helper()
	h := newTestHandler(t)
	h.limits = Limits{MaxOffset: testMaxOffset}
	return h
}

// TestHandlerRejectsOffsetOverCap: an offset above the cap is refused before
// any resolver runs, however it reaches the document.
func TestHandlerRejectsOffsetOverCap(t *testing.T) {
	h := offsetHandler(t)
	over := testMaxOffset + 1
	tests := []struct {
		name  string
		query string
		vars  map[string]interface{}
	}{
		{"literal in pagination", `{ blocks(pagination: {limit: 1, offset: 10001}) { nodes { number } } }`, nil},
		{"literal huge", `{ blocks(pagination: {limit: 1, offset: 2000000000}) { nodes { number } } }`, nil},
		{"scalar variable", `query($o: Int) { blocks(pagination: {limit: 1, offset: $o}) { nodes { number } } }`,
			map[string]interface{}{"o": over}},
		{"object variable", `query($p: PaginationInput) { blocks(pagination: $p) { nodes { number } } }`,
			map[string]interface{}{"p": map[string]interface{}{"limit": 1, "offset": over}}},
		{"variable default", `query($o: Int = 10001) { blocks(pagination: {limit: 1, offset: $o}) { nodes { number } } }`, nil},
		{"top level argument", `{ reorgs(limit: 1, offset: 10001) { height } }`, nil},
		{"aliased and fragment", `fragment F on Query { blocks(pagination: {offset: 10001}) { nodes { number } } } { a: latestHeight ...F }`, nil},
		{"fragment with variable default", `query($o: Int = 10001) { ...F } fragment F on Query { blocks(pagination: {offset: $o}) { nodes { number } } }`, nil},
		{"numeric string variable", `query($o: Int) { blocks(pagination: {offset: $o}) { nodes { number } } }`,
			map[string]interface{}{"o": "10001"}},
		{"beyond int32 variable", `query($o: Int) { blocks(pagination: {offset: $o}) { nodes { number } } }`,
			map[string]interface{}{"o": 99999999999.0}},
		{"token list", `{ tokens(pagination: {offset: 10001}) { nodes { address } } }`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := limitResponse(t, h, jsonRequest(t, tt.query, tt.vars))
			require.Equal(t, "OFFSET_TOO_LARGE", errorCode(out), "%v", out)
			assert.Nil(t, out["data"], "no resolver ran")
			errs := out["errors"].([]interface{})
			ext := errs[0].(map[string]interface{})["extensions"].(map[string]interface{})
			assert.EqualValues(t, testMaxOffset, ext["limit"])
			assert.Contains(t, errs[0].(map[string]interface{})["message"], "after")
		})
	}
}

// TestHandlerAcceptsOffsetAtCap: the cap itself is allowed, and so is a
// request without an offset.
func TestHandlerAcceptsOffsetAtCap(t *testing.T) {
	h := offsetHandler(t)
	for name, req := range map[string]struct {
		query string
		vars  map[string]interface{}
	}{
		"literal":  {`{ blocks(pagination: {limit: 1, offset: 10000}) { nodes { number } } }`, nil},
		"variable": {`query($p: PaginationInput) { blocks(pagination: $p) { nodes { number } } }`, map[string]interface{}{"p": map[string]interface{}{"offset": testMaxOffset}}},
		"none":     {`{ blocks(pagination: {limit: 1}) { nodes { number } } }`, nil},
		"negative": {`{ blocks(pagination: {limit: 1, offset: -3}) { nodes { number } } }`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			out := limitResponse(t, h, jsonRequest(t, req.query, req.vars))
			assert.Empty(t, errorCode(out), "%v", out)
			assert.NotNil(t, out["data"])
		})
	}
}

// TestHandlerCursorPageAtDepthStillWorks: a client that pages with after is
// not limited by the cap, however deep the cursor is.
func TestHandlerCursorPageAtDepthStillWorks(t *testing.T) {
	h := offsetHandler(t)
	q := `query($p: PaginationInput) { transactions(pagination: $p) { nodes { hash } pageInfo { endCursor } } }`
	out := limitResponse(t, h, jsonRequest(t, q, map[string]interface{}{"p": map[string]interface{}{"limit": 5, "after": "opaque-cursor-from-a-deep-page"}}))
	assert.NotEqual(t, "OFFSET_TOO_LARGE", errorCode(out), "%v", out)
}

// TestHandlerOffsetCapOff: a zero cap turns the check off.
func TestHandlerOffsetCapOff(t *testing.T) {
	h := newTestHandler(t)
	h.limits = Limits{MaxDepth: 15}
	out := limitResponse(t, h, jsonRequest(t, `{ blocks(pagination: {limit: 1, offset: 50000}) { nodes { number } } }`, nil))
	assert.NotEqual(t, "OFFSET_TOO_LARGE", errorCode(out))
	require.NotNil(t, out)
}

// TestHandlerOffsetOverflowIsReportedAsGiven: a value beyond int32 is
// reported as the client sent it, not as a made-up maximum.
func TestHandlerOffsetOverflowIsReportedAsGiven(t *testing.T) {
	h := offsetHandler(t)
	q := `query($o: Int) { blocks(pagination: {offset: $o}) { nodes { number } } }`
	for name, o := range map[string]interface{}{"number": 99999999999.0, "string": "99999999999"} {
		t.Run(name, func(t *testing.T) {
			out := limitResponse(t, h, jsonRequest(t, q, map[string]interface{}{"o": o}))
			require.Equal(t, "OFFSET_TOO_LARGE", errorCode(out), "%v", out)
			e := out["errors"].([]interface{})[0].(map[string]interface{})
			assert.Contains(t, e["message"], "99999999999")
			assert.Equal(t, "99999999999", e["extensions"].(map[string]interface{})["offset"])
		})
	}
	out := limitResponse(t, h, jsonRequest(t, `{ blocks(pagination: {offset: 99999999999999999999}) { nodes { number } } }`, nil))
	require.Equal(t, "OFFSET_TOO_LARGE", errorCode(out), "%v", out)
	e := out["errors"].([]interface{})[0].(map[string]interface{})
	assert.Equal(t, "99999999999999999999", e["extensions"].(map[string]interface{})["offset"])
}

// TestHandlerOffsetNameIsCaseSensitive: GraphQL argument and field names are
// case sensitive and the executor refuses unknown ones, so a differently
// cased name cannot reach a resolver as an offset.
func TestHandlerOffsetNameIsCaseSensitive(t *testing.T) {
	h := offsetHandler(t)
	out := limitResponse(t, h, jsonRequest(t, `{ blocks(pagination: {limit: 1, OFFSET: 10001}) { nodes { number } } }`, nil))
	assert.NotEmpty(t, out["errors"], "validation refuses the unknown field")
	assert.Nil(t, out["data"], "no resolver ran")
}
