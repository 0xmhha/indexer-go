package jsonrpc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// mustNewFilter creates a filter and fails the test when that errors.
func mustNewFilter(t testing.TB, fm *FilterManager, ft FilterType, lf *port.LogFilter, lastBlock uint64, decode bool) string {
	t.Helper()
	id, err := fm.NewFilter(ft, lf, lastBlock, decode)
	require.NoError(t, err)
	return id
}
