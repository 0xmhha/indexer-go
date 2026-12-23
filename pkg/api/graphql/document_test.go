package graphql

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/gqlerrors"
	"github.com/graphql-go/graphql/language/location"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/graphql-go/graphql/language/source"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/storage"
)

func documentTestHandler(t *testing.T) *Handler {
	t.Helper()
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	h, err := NewHandler(store, zap.NewNop())
	require.NoError(t, err)
	return h
}

// TestErrorLocationsMatchTheLibrary compares whole results with those of the
// library working on the document's text.
func TestErrorLocationsMatchTheLibrary(t *testing.T) {
	h := documentTestHandler(t)
	const refused = `a: block(number: "x") { hash } b: block(number: "y") { hash }`
	for name, text := range map[string]string{
		"one line":         `{ ` + refused + ` }`,
		"lf":               "{\n\n  " + strings.ReplaceAll(refused, " b:", "\n  b:") + "\n}\n",
		"crlf":             "{\r\n\r\n  " + strings.ReplaceAll(refused, " b:", "\r\n  b:") + "\r\n}\r\n",
		"cr":               "{\r\r  " + strings.ReplaceAll(refused, " b:", "\r  b:") + "\r}\r",
		"mixed":            "\n\r\r\n{\r\n\n\r  " + refused + "\r\n\r}",
		"non ascii":        "# 블록 é\n{ # 😀\n " + refused + "\n}",
		"non ascii crlf":   "{ #é\r\nnope }",
		"byte order mark":  "\ufeff{\n " + refused + "\n}",
		"unknown fields":   "query Q {\n  nope\r\n  block(number: \"1\") { hash\r nope }\n}",
		"two nodes":        "query Q($a: Int) {\n  latestHeight\n}\nquery Q($a: Int) {\n latestHeight }",
		"fragment cycle":   "{\n latestHeight ...F\n}\nfragment F on Query {\n ...G }\nfragment G on Query { ...F }",
		"unknown name":     "query A { latestHeight }\nquery B { latestHeight }",
		"no error":         "{ __typename }",
		"unused variables": "query($a: Int,\n $b: Int) { latestHeight }",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := parser.Parse(parser.ParseParams{Source: source.NewSource(&source.Source{Body: []byte(text), Name: "GraphQL request"})})
			require.NoError(t, err)
			schema := h.schema.schema
			want := &graphql.Result{}
			if validated := validateExecutionDocument(&schema, doc); !validated.IsValid {
				want.Errors = validated.Errors
			} else {
				want = h.executeParsed(t.Context(), schema, doc, "", nil)
			}
			got := h.Execute(t.Context(), text, nil)
			// Root fields run in no fixed order.
			for _, errs := range [][]gqlerrors.FormattedError{want.Errors, got.Errors} {
				slices.SortStableFunc(errs, func(a, b gqlerrors.FormattedError) int {
					return strings.Compare(fmt.Sprint(a.Path, a.Message), fmt.Sprint(b.Path, b.Message))
				})
			}
			require.Len(t, got.Errors, len(want.Errors))
			assert.Equal(t, want.Data, got.Data)
			for i := range want.Errors {
				assert.Equal(t, want.Errors[i].Message, got.Errors[i].Message)
				assert.Equal(t, want.Errors[i].Locations, got.Errors[i].Locations)
				assert.Equal(t, want.Errors[i].Path, got.Errors[i].Path)
			}
			if name != "no error" {
				require.NotEmpty(t, got.Errors)
			}
		})
	}
}

// TestServedErrorsAreLocated: the HTTP path locates validation and execution
// errors.
func TestServedErrorsAreLocated(t *testing.T) {
	h := documentTestHandler(t)
	for query, want := range map[string]string{
		"{\n\n nope }": `"locations":[{"line":3,"column":2}]`,
		"{\n\n\n  block(number: \"x\") { hash } }": `"locations":[{"line":4,"column":3}]`,
		"{ #\u00e9\r\nnope }":                      `"locations":[{"line":2,"column":0}]`,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/graphql?query="+url.QueryEscape(query), nil))
		assert.Contains(t, w.Body.String(), want, query)
	}
}

// FuzzPositionMatchesTheLibrary compares every offset, and one before and
// after the text.
func FuzzPositionMatchesTheLibrary(f *testing.F) {
	f.Add("{\n a\r\n b\r c }")
	f.Add("\r\n\n\r\r\n")
	f.Fuzz(func(t *testing.T, text string) {
		d := &document{text: []byte(text)}
		src := &source.Source{Body: []byte(text)}
		for at := -1; at <= len(text)+1; at++ {
			if want, got := location.GetLocation(src, at), d.position(at); want != got {
				t.Fatalf("offset %d of %q: %v, want %v", at, text, got, want)
			}
		}
	})
}

// TestErrorCostDoesNotGrowWithTheText: the memory allocated for a hundred
// errors is about that of one, however long the document is.
func TestErrorCostDoesNotGrowWithTheText(t *testing.T) {
	h := documentTestHandler(t)
	allocated := func(field string, n int) uint64 {
		var q strings.Builder
		q.WriteString("{ latestHeight ")
		for i := range n {
			fmt.Fprintf(&q, field, i)
		}
		q.WriteString("}" + strings.Repeat("\n", 100_000))
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		result := h.Execute(t.Context(), q.String(), nil)
		runtime.ReadMemStats(&after)
		require.GreaterOrEqual(t, len(result.Errors), n)
		return after.TotalAlloc - before.TotalAlloc
	}
	for name, field := range map[string]string{
		"execution":  ` a%d: block(number: "x") { hash } `,
		"validation": ` a%d: nope `,
	} {
		t.Run(name, func(t *testing.T) {
			allocated(field, 1)
			one, hundred := allocated(field, 1), allocated(field, 100)
			t.Logf("allocated: 1 error %d bytes, 100 errors %d bytes", one, hundred)
			assert.Less(t, hundred, one+32<<20)
		})
	}
}
