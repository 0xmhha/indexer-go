package mcp

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The protocol core holds no data: what it serves comes through the
// interfaces of its registries, so nothing it links, directly or not, reaches
// a node or a database, or belongs to one chain. go-ethereum/rpc is linked by
// internal/publicerror for its error type, so only direct imports of it are
// refused.
func TestPackageReachesNoNodeStorageOrChain(t *testing.T) {
	const module = "github.com/0xmhha/indexer-go/"
	forbidden := []string{
		module + "pkg/storage", module + "internal/storage",
		module + "internal/rpcproxy", module + "internal/rpcbatch", module + "internal/client",
		module + "pkg/rpcpool", module + "x",
		"github.com/ethereum/go-ethereum/ethclient",
		"github.com/cockroachdb/pebble", "github.com/jackc/pgx",
	}
	list := func(args ...string) []string {
		cmd := exec.Command("go", append([]string{"list"}, args...)...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		require.NoError(t, err, stderr.String())
		return strings.Fields(string(out))
	}
	for _, dep := range list("-deps", ".") {
		for _, prefix := range forbidden {
			if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
				t.Errorf("pkg/mcp links %s", dep)
			}
		}
	}
	require.NotContains(t, list("-f", `{{join .Imports "\n"}}`, "."), "github.com/ethereum/go-ethereum/rpc")
}
