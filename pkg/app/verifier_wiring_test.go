package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/client"
	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

func TestVerifierAllowedVersionsReachCompiler(t *testing.T) {
	v := config.VerifierConfig{
		SolcBinDir: "bin", SolcCacheDir: "cache", MaxCompilationTime: 7,
		AutoDownload: true, AllowedVersions: []string{"0.8.20"},
	}

	require.Equal(t, &compiler.Config{
		BinDir: "bin", CacheDir: "cache", MaxCompilationTime: 7, CacheEnabled: true,
		AutoDownload: true, AllowedVersions: []string{"0.8.20"},
	}, newCompilerConfig(v))
}

func TestVerifierWarnsOfUnrestrictedDownload(t *testing.T) {
	srv := testchain.NewServer(testchain.BuildDefault().Chain)
	t.Cleanup(srv.Close)
	cl, err := client.NewClient(&client.Config{Endpoint: srv.URL(), Timeout: time.Second, Logger: zap.NewNop()})
	require.NoError(t, err)
	t.Cleanup(cl.Close)

	tests := []struct {
		name     string
		download bool
		allowed  []string
		warns    int
	}{
		{"download without a list", true, nil, 1},
		{"download with a list", true, []string{"0.8.20"}, 0},
		{"no download", false, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, logs := observer.New(zap.InfoLevel)
			cfg := config.NewConfig()
			cfg.Verifier = config.VerifierConfig{
				Enabled: true, SolcBinDir: t.TempDir(), SolcCacheDir: t.TempDir(), MaxCompilationTime: 5,
				AutoDownload: tt.download, AllowedVersions: tt.allowed,
			}
			a := &App{config: cfg, client: cl, logger: zap.New(core)}

			require.NoError(t, a.initContractVerifier())
			t.Cleanup(func() { require.NoError(t, a.contractVerifier.Close()) })

			require.Equal(t, tt.warns, logs.FilterMessage(msgUnrestrictedDownload).Len())
		})
	}

	t.Run("an invalid entry builds no verifier", func(t *testing.T) {
		cfg := config.NewConfig()
		cfg.Verifier = config.VerifierConfig{
			Enabled: true, SolcBinDir: t.TempDir(), SolcCacheDir: t.TempDir(), MaxCompilationTime: 5,
			AllowedVersions: []string{"0.8"},
		}
		a := &App{config: cfg, client: cl, logger: zap.NewNop()}

		require.ErrorIs(t, a.initContractVerifier(), compiler.ErrInvalidVersion)
		require.Nil(t, a.contractVerifier)
	})
}
