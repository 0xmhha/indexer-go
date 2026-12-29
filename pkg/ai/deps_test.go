package ai

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// An answer for an agent is built from what is already stored: nothing this
// package links, directly or not, reaches a node or a database, or belongs to
// one chain.
func TestPackageReachesNoNodeStorageOrChain(t *testing.T) {
	const module = "github.com/0xmhha/indexer-go/"
	forbidden := []string{
		module + "pkg/storage", module + "internal/storage",
		module + "internal/rpcproxy", module + "internal/rpcbatch", module + "internal/client",
		module + "pkg/rpcpool", module + "x",
		"github.com/ethereum/go-ethereum/rpc", "github.com/ethereum/go-ethereum/ethclient",
		"github.com/cockroachdb/pebble", "github.com/jackc/pgx",
	}

	cmd := exec.Command("go", "list", "-deps", ".")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, stderr.String())
	for _, dep := range strings.Fields(string(out)) {
		for _, prefix := range forbidden {
			if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
				t.Errorf("pkg/ai links %s", dep)
			}
		}
	}
}
