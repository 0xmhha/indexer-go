package anomaly_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestImportsNoImplementation keeps the detectors' package free of chain
// profiles, storage implementations and node clients, following imports
// transitively.
func TestImportsNoImplementation(t *testing.T) {
	const module = "github.com/0xmhha/indexer-go/"
	out, err := exec.Command("go", "list", "-deps", ".", "./anomalytest", "./rules",
		"./baseline", "./celrule").Output()
	require.NoError(t, err)
	forbidden := []string{
		module + "x/", module + "pkg/storage", module + "internal/client", module + "internal/rpcproxy",
		module + "internal/rpcbatch", module + "pkg/rpcpool", module + "pkg/source", module + "pkg/chains",
		"github.com/cockroachdb/pebble", "github.com/jackc/", "github.com/ethereum/go-ethereum/rpc",
		"github.com/ethereum/go-ethereum/ethclient",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, bad := range forbidden {
			if strings.HasPrefix(dep, bad) {
				t.Errorf("pkg/anomaly depends on %s", dep)
			}
		}
	}
}
