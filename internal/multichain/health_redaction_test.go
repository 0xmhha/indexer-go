package multichain

import (
	"errors"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

// TestHealthStatusHidesTheNodeURL: the last error of a chain's health, which
// the health checker logs, keeps only the scheme and host of a node URL.
func TestHealthStatusHidesTheNodeURL(t *testing.T) {
	failure := &url.Error{Op: "Post", URL: "http://node.invalid/hidden-path?k=hidden-query", Err: errors.New("refused")}
	const want = `Post "http://node.invalid": refused`

	t.Run("node height read", func(t *testing.T) {
		ci := NewChainInstance(testChainConfig("a"), nil, zap.NewNop())
		ci.Indexer = &observedIndexer{fakeIndexer: &fakeIndexer{}, err: failure}
		assert.Equal(t, want, ci.HealthCheck(t.Context()).LastError)
	})
	t.Run("chain failure", func(t *testing.T) {
		ci := NewChainInstance(testChainConfig("a"), nil, zap.NewNop())
		ci.lastError = failure
		assert.Equal(t, want, ci.HealthCheck(t.Context()).LastError)
	})
}
