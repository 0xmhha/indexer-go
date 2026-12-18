package fetch

import (
	"testing"
	"time"

	"go.uber.org/zap"
)

// ============================================================================
// Fetcher getter/setter Tests
// ============================================================================

func newTestFetcherForHelpers(t *testing.T) *Fetcher {
	t.Helper()
	client := newMockClient()
	storage := newMockStorage()
	config := &Config{
		StartHeight: 0,
		BatchSize:   10,
		MaxRetries:  3,
		RetryDelay:  time.Second,
	}
	return NewFetcher(client, storage, config, zap.NewNop(), nil)
}

func TestFetcher_SetGetChainID(t *testing.T) {
	f := newTestFetcherForHelpers(t)

	if f.GetChainID() != "" {
		t.Error("expected empty chain ID initially")
	}

	f.SetChainID("stable-mainnet")
	if f.GetChainID() != "stable-mainnet" {
		t.Errorf("expected stable-mainnet, got %s", f.GetChainID())
	}
}

// ============================================================================
// Mock implementations
// ============================================================================
