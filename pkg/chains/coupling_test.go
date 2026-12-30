package chains_test

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// chainNeutral lists directories (relative to pkg/) that must work for
// every chain. They may use pkg/chains and pkg/core but not a specific
// chain profile; chain behaviour reaches them through registries in
// pkg/chains and in the packages themselves (API, storage keyspace, event
// codecs). The chain profiles are the chain-specific code outside this
// list; pkg/app links the generic EVM profile only. The checks live in
// coupling_check_test.go and run against fixtures in coupling_fixture_test.go.
var chainNeutral = []string{
	"chainfeed", "window", "capture", "feed", "fetch", "api", "source", "feature",
	"features", "storage", "events", "core", "rpcpool", "startup", "anomaly",
	"execution", "nodefeed", "stream", "declared", "ai", "mcp",
	"../internal", "../cmd/cli", "../cmd/flags", "../execwire",
}

// TestChainNeutralPackagesDoNotImportProfiles keeps chain-specific code in
// the profiles (chain profile design, section 3).
func TestChainNeutralPackagesDoNotImportProfiles(t *testing.T) {
	violations, err := neutralProfileViolations(repoRoot, chainNeutral)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

// TestOnlyProductsImportChains: chain code lives under x/<chain> and is
// linked in by the binaries built for it (x/<chain>/cmd), never by the
// engine, its packages or the indexer command; chains do not import each
// other. Tests may link chains in.
func TestOnlyProductsImportChains(t *testing.T) {
	violations, err := chainLinkViolations(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

// TestCapabilitiesStayChainNeutral: a capability (pkg/chains/capabilities/*)
// is shared by chain profiles, so it names no chain. It may use the engine's
// neutral packages (pkg/chains, pkg/chains/evm, pkg/core) but imports no
// x/<chain> code, no other profile's package and no application wiring.
// Profiles import capabilities; chain-neutral packages never do
// (TestChainNeutralPackagesDoNotImportProfiles covers that direction for the
// directories it lists, and the check below for every package outside
// pkg/chains and x).
func TestCapabilitiesStayChainNeutral(t *testing.T) {
	violations, err := capabilityViolations(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range violations {
		t.Error(v)
	}
}

// TestAAProcessorsDoNotImportFetch keeps pkg/features/aa below pkg/fetch. The
// aa features (internal/features/aa) import both, so a reverse import from
// the processors to the fetcher would not form a cycle and would go
// unnoticed without this check. It follows imports transitively.
func TestAAProcessorsDoNotImportFetch(t *testing.T) {
	const processors = "github.com/0xmhha/indexer-go/pkg/features/aa"
	const fetcher = "github.com/0xmhha/indexer-go/pkg/fetch"

	cmd := exec.Command("go", "list", "-deps", processors)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -deps %s: %v\n%s", processors, err, stderr.String())
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep == fetcher || strings.HasPrefix(dep, fetcher+"/") {
			t.Errorf("%s imports %s (directly or through another package)", processors, dep)
		}
	}
}
