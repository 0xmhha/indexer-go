package app

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// TestAPIExecutionTimeLimitIsWiredFromConfig: the execution time limit of the
// configuration reaches the GraphQL handler of an App. The limit of 1ns ends
// every query before it starts.
func TestAPIExecutionTimeLimitIsWiredFromConfig(t *testing.T) {
	base := newAuthTestApp(t, func(cfg *config.Config) {
		cfg.API.GraphQL.MaxExecutionTime = time.Nanosecond
	})
	res, err := http.Post(base+"/graphql", "application/json", strings.NewReader(`{"query":"{ latestHeight }"}`))
	require.NoError(t, err)
	defer func() { require.NoError(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Contains(t, string(body), `"code":"QUERY_TIMEOUT"`)
}
