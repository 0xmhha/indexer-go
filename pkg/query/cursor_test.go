package query_test

import (
	"encoding/base64"
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/query"
)

// cursorSpec orders by a column of each kind a key can have, in mixed
// directions.
func cursorSpec() query.Spec {
	return query.Spec{
		Root:   "erc20_transfers",
		Select: []query.Ref{ref("erc20_transfers", "value")},
		Filters: []query.Filter{{Column: ref("erc20_transfers", "from_addr"), Op: query.OpEqual,
			Values: []query.Value{query.Bytes([]byte{0xaa})}}},
		OrderBy: []query.Order{
			{Column: ref("erc20_transfers", "value"), Descending: true},
			{Column: ref("erc20_transfers", "tx_hash")},
			{Column: ref("erc20_transfers", "log_index"), Descending: true},
		},
		Limit: 2,
	}
}

func cursorKeys() []query.Value {
	return []query.Value{query.Numeric(big.NewInt(1000)), query.Bytes([]byte{1, 2}), query.Int(3)}
}

func TestCursorRoundTrip(t *testing.T) {
	c := core(t)
	s := cursorSpec()
	first, err := c.Compile(s)
	require.NoError(t, err)
	after, err := first.Cursor(cursorKeys())
	require.NoError(t, err)
	assert.NotContains(t, after, "erc20", "the cursor is opaque")
	assert.LessOrEqual(t, len(after), query.MaxCursorLength)

	s.After, s.Limit = after, 7 // the page size may change between pages
	next, err := c.Compile(s)
	require.NoError(t, err)
	const v, h, i = `"erc20_transfers"."value"`, `"erc20_transfers"."tx_hash"`, `"erc20_transfers"."log_index"`
	assert.Equal(t, `SELECT `+v+`::text, `+v+`::text, `+h+`, `+i+
		` FROM "erc20_transfers" AS "erc20_transfers"`+
		` WHERE "erc20_transfers"."from_addr" = $1`+
		` AND `+v+` <= $2::numeric`+
		` AND (`+v+` < $2::numeric`+
		` OR (`+v+` = $2::numeric AND `+h+` > $3)`+
		` OR (`+v+` = $2::numeric AND `+h+` = $3 AND `+i+` < $4))`+
		` ORDER BY `+v+` DESC, `+h+`, `+i+` DESC LIMIT $5`, next.SQL)
	assert.Equal(t, []any{[]byte{0xaa}, "1000", []byte{1, 2}, int64(3), int64(8)}, next.Args)

	again, err := next.Cursor(cursorKeys())
	require.NoError(t, err)
	assert.Equal(t, after, again)
}

func TestCursorOfOneKey(t *testing.T) {
	c := core(t)
	s := blockSpec()
	first, err := c.Compile(s)
	require.NoError(t, err)
	s.After, err = first.Cursor([]query.Value{query.Uint(42)})
	require.NoError(t, err)
	q, err := c.Compile(s)
	require.NoError(t, err)
	assert.Equal(t, `SELECT "blocks"."data", "blocks"."number" FROM "exec_visible_blocks" AS "blocks"`+
		` WHERE "blocks"."number" > $1 ORDER BY "blocks"."number" LIMIT $2`, q.SQL)
	assert.Equal(t, []any{int64(42), int64(11)}, q.Args)
}

func TestCursorOfAnotherQueryIsRefused(t *testing.T) {
	c := core(t)
	first, err := c.Compile(cursorSpec())
	require.NoError(t, err)
	after, err := first.Cursor(cursorKeys())
	require.NoError(t, err)
	cases := map[string]func(*query.Spec){
		"another filter value": func(s *query.Spec) { s.Filters[0].Values = []query.Value{query.Bytes([]byte{0xbb})} },
		"another filter column": func(s *query.Spec) {
			s.Filters[0].Column = ref("erc20_transfers", "to_addr")
		},
		"another operator":  func(s *query.Spec) { s.Filters[0].Op = query.OpIn },
		"no filter":         func(s *query.Spec) { s.Filters = nil },
		"another direction": func(s *query.Spec) { s.OrderBy[1].Descending = true },
		"another selection": func(s *query.Spec) { s.Select = []query.Ref{ref("erc20_transfers", "contract")} },
		"another join":      func(s *query.Spec) { s.Joins = []string{"erc20_transaction"} },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			s := cursorSpec()
			edit(&s)
			s.After = after
			_, err := c.Compile(s)
			require.ErrorIs(t, err, query.ErrInvalidCursor)
		})
	}
}

func TestCursorTampering(t *testing.T) {
	c := core(t)
	first, err := c.Compile(cursorSpec())
	require.NoError(t, err)
	after, err := first.Cursor(cursorKeys())
	require.NoError(t, err)
	raw, err := base64.RawURLEncoding.DecodeString(after)
	require.NoError(t, err)
	enc := func(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
	with := func(i int, b byte) string {
		out := append([]byte{}, raw...)
		out[i] = b
		return enc(out)
	}
	cases := map[string]string{
		"not base64":         "!!!",
		"padded":             after + "=",
		"another version":    with(0, raw[0]+1),
		"another shape":      with(1, raw[1]^0xff),
		"trailing bytes":     enc(append(append([]byte{}, raw...), 0)),
		"too long":           strings.Repeat("A", query.MaxCursorLength+1),
		"too long, not read": strings.Repeat("!", 1<<20),
	}
	for n := 1; n < len(raw); n++ {
		cases["truncated to "+strings.Repeat("i", n)] = enc(raw[:n])
	}
	for name, cursor := range cases {
		s := cursorSpec()
		s.After = cursor
		_, err := c.Compile(s)
		assert.ErrorIs(t, err, query.ErrInvalidCursor, name)
	}
	// Every changed byte is refused or read as another position of the same
	// query: the SQL does not depend on the cursor's content.
	s := cursorSpec()
	s.After = after
	want, err := c.Compile(s)
	require.NoError(t, err)
	for i := range raw {
		for _, b := range []byte{raw[i] ^ 1, raw[i] ^ 0x80, 0, 0xff} {
			s.After = with(i, b)
			got, err := c.Compile(s)
			if err != nil {
				assert.ErrorIs(t, err, query.ErrInvalidCursor)
				continue
			}
			assert.Equal(t, want.SQL, got.SQL)
		}
	}
}

func TestCursorRefusesKeys(t *testing.T) {
	first, err := core(t).Compile(cursorSpec())
	require.NoError(t, err)
	cases := map[string][]query.Value{
		"too few":    cursorKeys()[:2],
		"wrong kind": {query.Int(1), query.Int(1), query.Int(1)},
		"zero value": {query.Value{}, query.Bytes([]byte{1}), query.Int(1)},
		"too large":  {query.Numeric(big.NewInt(1)), query.Bytes(make([]byte, query.MaxBytesValue+1)), query.Int(1)},
	}
	for name, keys := range cases {
		_, err := first.Cursor(keys)
		assert.ErrorIs(t, err, query.ErrInvalidKey, name)
	}
}

// The longest keys a compiled query accepts make a cursor it accepts.
func TestCursorLengthBound(t *testing.T) {
	long := query.Bytes(make([]byte, query.MaxBytesValue))
	s := query.Spec{Root: "blocks", Select: []query.Ref{ref("blocks", "data")}, Limit: 1,
		OrderBy: []query.Order{{Column: ref("blocks", "hash")}, {Column: ref("blocks", "parent_hash")},
			{Column: ref("blocks", "miner")}, {Column: ref("blocks", "number")}}}
	c := core(t)
	q, err := c.Compile(s)
	require.NoError(t, err)
	s.After, err = q.Cursor([]query.Value{long, long, long, query.Int(-1 << 63)})
	require.NoError(t, err)
	_, err = c.Compile(s)
	require.NoError(t, err)

	var e query.Spec
	erc20Spec(&e)
	wide := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	e.OrderBy = append([]query.Order{{Column: ref("erc20_transfers", "value")}, {Column: ref("erc20_transfers", "contract")}}, e.OrderBy...)
	q, err = c.Compile(e)
	require.NoError(t, err)
	e.After, err = q.Cursor([]query.Value{query.Numeric(new(big.Int).Neg(wide)), long, long, query.Int(1)})
	require.NoError(t, err)
	_, err = c.Compile(e)
	require.NoError(t, err)
}

// A filter means something else in AnyOf than in Filters, so a cursor of the
// one is refused by the other.
func TestCursorSeparatesFiltersFromAnyOf(t *testing.T) {
	c := core(t)
	filters := cursorSpec()
	filters.Filters = append(filters.Filters, query.Filter{Column: ref("erc20_transfers", "to_addr"),
		Op: query.OpEqual, Values: []query.Value{query.Bytes([]byte{0xbb})}})
	anyOf := filters
	anyOf.Filters, anyOf.AnyOf = nil, filters.Filters
	split := filters
	split.Filters, split.AnyOf = filters.Filters[:1], filters.Filters[1:]
	specs := []query.Spec{filters, anyOf, split}
	for i, from := range specs {
		q, err := c.Compile(from)
		require.NoError(t, err)
		after, err := q.Cursor(cursorKeys())
		require.NoError(t, err)
		for j, to := range specs {
			to.After = after
			_, err := c.Compile(to)
			if i == j {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, query.ErrInvalidCursor, "cursor %d read by spec %d", i, j)
			}
		}
	}
}
