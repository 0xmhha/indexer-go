package app

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestRoleBuildsOnlyServedServices: the RPC proxy and the contract verifier
// serve the API, so an ingest process, which serves health and metrics only,
// builds neither and says once that verifier.enabled is ignored. Shutdown
// releases what each role built.
func TestRoleBuildsOnlyServedServices(t *testing.T) {
	sc := testchain.BuildDefault()

	ingestRelease := []string{stepAPIServer, stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}
	tests := []struct {
		name     string
		role     string
		api      bool
		verifier bool
		builds   bool
		warns    int
		release  []string
	}{
		{"ingest with the verifier enabled", config.RoleIngest, true, true, false, 1, ingestRelease},
		{"ingest with the verifier disabled", config.RoleIngest, true, false, false, 0, ingestRelease},
		{"ingest without an API server", config.RoleIngest, false, true, false, 1,
			[]string{stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}},
		{"all with the verifier enabled", config.RoleAll, true, true, true, 0,
			[]string{stepAPIServer, stepRPCProxy, stepVerifier, stepDetach, stepFetcher, stepEventBus, stepStorage, stepClient}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := testchain.NewServer(sc.Chain)
			t.Cleanup(srv.Close)
			before := goleak.IgnoreCurrent()
			cfg := singleChainConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"), tt.role)
			cfg.API.Enabled = tt.api
			cfg.API.Host = "127.0.0.1"
			cfg.API.Port = freeAPIPort(t)
			cfg.Verifier.Enabled = tt.verifier
			cfg.Verifier.AutoDownload = false
			cfg.Verifier.SolcBinDir = t.TempDir()
			cfg.Verifier.SolcCacheDir = t.TempDir()

			core, logs := observer.New(zapcore.WarnLevel)
			rec := &releaseRecorder{}
			a, err := newApp(cfg, zap.New(core), StartOptions{releaseTrace: rec.record})
			require.NoError(t, err)
			t.Cleanup(a.Shutdown)

			require.Equal(t, tt.builds, a.rpcProxy != nil, "RPC proxy")
			require.Equal(t, tt.builds, a.contractVerifier != nil, "contract verifier")
			require.Equal(t, tt.warns, logs.FilterMessageSnippet("verifier.enabled is ignored").Len())

			a.Shutdown()
			require.Equal(t, tt.release, rec.take())
			// Closing the node ends the idle connections its client left
			// behind; what remains would be the App's goroutines.
			srv.Close()
			goleak.VerifyNone(t, before)
		})
	}
}
