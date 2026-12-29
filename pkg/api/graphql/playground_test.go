package graphql

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestPlaygroundAssetsAreFixed: what the playground page loads from another
// host names an exact version, and the browser checks every script and
// stylesheet against its hash.
func TestPlaygroundAssetsAreFixed(t *testing.T) {
	w := httptest.NewRecorder()
	(&Handler{logger: zap.NewNop()}).PlaygroundHandlerAt("/graphql")(w, httptest.NewRequest(http.MethodGet, "/playground", nil))
	page := w.Body.String()

	external := regexp.MustCompile(`<(link|script)[^>]*"https?://[^>]*>`).FindAllString(page, -1)
	require.Len(t, external, 3)
	require.Equal(t, 3, strings.Count(page, "://"), "every external address is in one of those elements")
	version := regexp.MustCompile(`"https://[^"@]+@\d+\.\d+\.\d+/[^"]+"`)
	hash := regexp.MustCompile(` integrity="sha384-[A-Za-z0-9+/]{64}" crossorigin="anonymous"`)
	for _, element := range external {
		assert.Regexp(t, version, element)
		if !strings.Contains(element, `rel="shortcut icon"`) { // browsers check no icon
			assert.Regexp(t, hash, element)
		}
	}
}
