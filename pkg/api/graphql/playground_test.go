package graphql

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPlaygroundAssetsAreFixed: the page loads three files from another host,
// each of a fixed version, and the browser checks the script and the
// stylesheet by hash. The GraphQL path answers a browser with the same page.
func TestPlaygroundAssetsAreFixed(t *testing.T) {
	h := newTestHandler(t)
	w := httptest.NewRecorder()
	h.PlaygroundHandlerAt("/chains/1/graphql")(w, httptest.NewRequest(http.MethodGet, "/chains/1/playground", nil))
	page := w.Body.String()

	const files = "https://cdn.jsdelivr.net/npm/graphql-playground-react@1.7.28/build/"
	rest := page
	for _, element := range []string{
		`<link rel="stylesheet" href="` + files + `static/css/index.css" integrity="sha384-xb+UHILNN4fV3NgQMTjXk0x9A80U0hmkraTFvucUYTILJymGT8E1Aq2278NSi5+3" crossorigin="anonymous" />`,
		`<link rel="shortcut icon" href="` + files + `favicon.png" />`, // browsers check no icon
		`<script src="` + files + `static/js/middleware.js" integrity="sha384-ardaO17esJ2ZxvY24V1OE6X4j+Z3WKgGMptrlDLmD+2w/JC3nbQ5ZfKGY2zfOPEE" crossorigin="anonymous"></script>`,
	} {
		require.Equal(t, 1, strings.Count(page, element), element)
		rest = strings.Replace(rest, element, "", 1)
	}
	assert.NotContains(t, rest, "//", "nothing else of another host")

	r := httptest.NewRequest(http.MethodGet, "/chains/1/graphql", nil)
	r.Header.Set("Accept", "text/html")
	browser := httptest.NewRecorder()
	h.ServeHTTP(browser, r)
	assert.Equal(t, page, browser.Body.String())
}
