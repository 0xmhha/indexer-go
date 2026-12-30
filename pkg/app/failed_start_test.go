package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestFailedStartReleasesRPCProxy: a start that fails while creating the API
// server releases the RPC proxy it had started, so a retry in the same
// process does not inherit its goroutines.
func TestFailedStartReleasesRPCProxy(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	t.Cleanup(srv.Close)

	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
	cfg.API.Enabled = true
	enableTestChainFeatures(cfg)
	// Valid for the application's own checks, refused by the API server's.
	cfg.API.Port = 0

	opts := goleak.IgnoreCurrent()
	_, err := NewApp(cfg, zap.NewNop(), false, "")
	require.ErrorContains(t, err, "failed to create API server")
	// Closing the node ends the idle connections its client left behind;
	// what remains would be the proxy's cache cleanup.
	srv.Close()
	goleak.VerifyNone(t, opts)
}
