package query_test

import (
	"math/big"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/query"
)

// identifiers returns every name the core catalog may put into SQL.
func identifiers(c *query.Catalog) map[string]bool {
	out := map[string]bool{}
	for _, t := range c.Tables() {
		out[t.Name], out[t.View] = true, true
		for _, col := range t.Columns {
			out[col.Name] = true
		}
	}
	delete(out, "")
	return out
}

// fuzzInput is what a fuzzed spec is built from.
type fuzzInput struct {
	root, table, column, join, op, key string
	anyOf                              bool
	b                                  []byte
	n                                  int64
	after                              string
	limit                              int
}

// spec builds the spec of in. Its filter takes the first of a bytes, integer
// and numeric value that compiles.
func (in fuzzInput) spec(c *query.Catalog) query.Spec {
	s := query.Spec{Root: in.root, Select: []query.Ref{ref(in.table, in.column)}, After: in.after, Limit: in.limit,
		OrderBy: []query.Order{{Column: ref(in.root, in.key), Descending: in.n&1 == 1}}}
	if in.join != "" {
		s.Joins = []string{in.join}
	}
	if in.op == "" {
		return s
	}
	for _, v := range []query.Value{query.Bytes(in.b), query.Int(in.n), query.Numeric(big.NewInt(in.n))} {
		f := query.Filter{Column: ref(in.table, in.column), Op: query.Operator(in.op), Values: []query.Value{v}}
		if f.Op == query.OpIsNull || f.Op == query.OpIsNotNull {
			f.Values = nil
		}
		if in.anyOf {
			s.AnyOf = []query.Filter{f, f}
		} else {
			s.Filters = []query.Filter{f}
		}
		if _, err := c.Compile(s); err == nil {
			break
		}
	}
	return s
}

// fuzzSeeds returns the seeds that compile.
func fuzzSeeds() []fuzzInput {
	addr := []byte{0xde, 0xad, 0xbe, 0xef}
	return []fuzzInput{
		{root: "blocks", table: "blocks", column: "number", op: "eq", key: "number", n: 7, limit: 10},
		{root: "blocks", table: "blocks", column: "number", op: "gte", key: "number", n: 123456789, limit: 1},
		{root: "transactions", table: "transactions", column: "from_addr", join: "transaction_receipt", op: "in", key: "hash", b: addr, limit: 200},
		{root: "transactions", table: "transactions", column: "to_addr", op: "is_null", key: "hash", limit: 5},
		{root: "transactions", table: "transactions", column: "to_addr", op: "eq", key: "hash", anyOf: true, b: addr, limit: 5},
		{root: "address_transactions", table: "address_transactions", column: "address", op: "eq", key: "id", anyOf: true, b: addr, n: 1, limit: 50},
	}
}

// The fuzz test starts from specs that reach the writer of the SQL.
func TestFuzzSeedsCompile(t *testing.T) {
	c := core(t)
	for _, seed := range fuzzSeeds() {
		s := seed.spec(c)
		q, err := c.Compile(s)
		require.NoError(t, err, "%+v", seed)
		assert.NotEmpty(t, append(s.Filters, s.AnyOf...), "%+v", seed)
		assertNoValues(t, identifiers(c), q.SQL)
	}
}

var (
	placeholder = regexp.MustCompile(`\$[0-9]+`)
	sqlWord     = regexp.MustCompile(`[A-Za-z0-9_]+`)
)

// assertNoValues checks that sql holds catalog identifiers, keywords,
// punctuation and placeholders only: no value can be part of it.
func assertNoValues(t *testing.T, known map[string]bool, sql string) {
	t.Helper()
	keywords := strings.Fields("SELECT FROM AS JOIN ON WHERE AND OR IN IS NOT NULL ORDER BY DESC LIMIT text numeric")
	parts := strings.Split(sql, `"`)
	for i, part := range parts {
		if i%2 == 1 {
			assert.True(t, known[part], "identifier %q in %s", part, sql)
			continue
		}
		rest := placeholder.ReplaceAllString(part, "")
		assert.Regexp(t, `^[A-Za-z .,()<=>:]*$`, rest, "outside identifiers in %s", sql)
		for _, word := range sqlWord.FindAllString(rest, -1) {
			assert.Contains(t, keywords, word, "word in %s", sql)
		}
	}
}

// FuzzCompile compiles specs built from arbitrary names, values and
// cursors: it may refuse them, but never panics, names only catalog
// identifiers and never writes a value into the SQL text.
func FuzzCompile(f *testing.F) {
	add := func(in fuzzInput) {
		f.Add(in.root, in.table, in.column, in.join, in.op, in.key, in.anyOf, in.b, in.n, in.after, in.limit)
	}
	for _, seed := range fuzzSeeds() {
		add(seed)
	}
	add(fuzzInput{root: `"; DROP TABLE blocks;--`, table: "blocks", column: `1; --`, join: "x", op: "; --", key: `"`,
		b: []byte("'; DROP TABLE blocks; --"), n: 1 << 62, after: "AAAA", limit: 1})
	c, err := query.CoreCatalog()
	if err != nil {
		f.Fatal(err)
	}
	known := identifiers(c)
	f.Fuzz(func(t *testing.T, root, table, column, join, op, key string, anyOf bool, b []byte, n int64, after string, limit int) {
		in := fuzzInput{root, table, column, join, op, key, anyOf, b, n, after, limit}
		q, err := c.Compile(in.spec(c))
		if err != nil {
			assert.Empty(t, q.SQL)
			return
		}
		assertNoValues(t, known, q.SQL)
		// Other values of the same kinds compile to the same text.
		if after != "" {
			return // the cursor is bound to the values
		}
		in.b = append([]byte{}, b...)
		for i := range in.b {
			in.b[i] ^= 0x5a
		}
		in.n ^= 2
		again, err := c.Compile(in.spec(c))
		if err == nil {
			assert.Equal(t, q.SQL, again.SQL)
		}
	})
}
