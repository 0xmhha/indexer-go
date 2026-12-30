package tools

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The tools read storage ports: nothing they link, directly or not, reaches a
// node or a database, or belongs to one chain, and they do not use the
// notification service.
func TestPackageReachesNoNodeStorageOrChain(t *testing.T) {
	const module = "github.com/0xmhha/indexer-go/"
	forbidden := []string{
		module + "pkg/storage", module + "internal/storage",
		module + "internal/rpcproxy", module + "internal/rpcbatch", module + "internal/client",
		module + "pkg/rpcpool", module + "internal/notifications", module + "x",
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
				t.Errorf("pkg/mcp/tools links %s", dep)
			}
		}
	}
	require.NotContains(t, list("-f", `{{join .Imports "\n"}}`, "."), "github.com/ethereum/go-ethereum/rpc")
}
