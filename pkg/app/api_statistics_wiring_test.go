package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
)

// TestStatisticSlotsAreWiredFromConfig: api.max_concurrent_statistics reaches
// the API server of an App. The test takes its one slot, so a statistic query
// waits its whole wait and is refused.
func TestStatisticSlotsAreWiredFromConfig(t *testing.T) {
	var built *App
	base := newAuthTestAppWith(t, func(cfg *config.Config) {
		cfg.API.MaxConcurrentStatistics = 1
	}, &built)
	release, err := built.apiServer.RootStatisticGate().Acquire(context.Background())
	require.NoError(t, err)
	defer release()

	res, err := http.Post(base+"/graphql", "application/json", strings.NewReader(`{"query":"{ topMiners { address } }"}`))
	require.NoError(t, err)
	defer func() { require.NoError(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"code":"RETRY_LATER"`)
}
