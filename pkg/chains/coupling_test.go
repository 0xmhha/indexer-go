package chains_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// chainNeutral lists directories (relative to pkg/) that must work for
// every chain. They may use pkg/chains and pkg/core but not a specific
// chain profile; chain behaviour reaches them through registries in
// pkg/chains and in the packages themselves (API, storage keyspace, event
// codecs). The chain profiles are the chain-specific code outside this
// list; pkg/app links the generic EVM profile only.
var chainNeutral = []string{
	"chainfeed", "window", "capture", "feed", "fetch", "api", "source", "feature",
	"features", "storage", "events", "core", "rpcpool", "startup",
	"../internal", "../cmd/cli", "../cmd/flags",
}

// TestChainNeutralPackagesDoNotImportProfiles keeps chain-specific code in
// the profiles (chain profile design, section 3).
func TestChainNeutralPackagesDoNotImportProfiles(t *testing.T) {
	const profiles = "github.com/0xmhha/indexer-go/pkg/chains/"
	fset := token.NewFileSet()
	for _, dir := range chainNeutral {
		root := filepath.Join("..", dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if strings.HasPrefix(p, profiles) {
					t.Errorf("%s imports chain profile %s", path, p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestOnlyProductsImportChains: chain code lives under x/<chain> and is
// linked in by the binaries built for it (x/<chain>/cmd), never by the
// engine, its packages or the indexer command; chains do not import each
// other. Tests may link chains in.
func TestOnlyProductsImportChains(t *testing.T) {
	const module = "github.com/0xmhha/indexer-go/"
	fset := token.NewFileSet()
	repo := filepath.Join("..", "..")
	for _, dir := range []string{"pkg", "internal", "cmd", "x"} {
		err := filepath.WalkDir(filepath.Join(repo, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(repo, path)
			rel = filepath.ToSlash(rel)
			if strings.Contains(rel, "/testdata/") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			own := ""
			if parts := strings.Split(rel, "/"); parts[0] == "x" {
				own = "x/" + parts[1]
			}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				target, ok := strings.CutPrefix(p, module)
				if !ok || !strings.HasPrefix(target, "x/") {
					continue
				}
				chain := "x/" + strings.Split(target, "/")[1]
				if own == "" {
					t.Errorf("%s imports %s: only x/<chain> code and tests link chains in", rel, p)
				} else if chain != own {
					t.Errorf("%s imports %s: chains do not import each other", rel, p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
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
	const (
		module       = "github.com/0xmhha/indexer-go/"
		capabilities = module + "pkg/chains/capabilities/"
	)
	forbidden := []string{module + "x/", module + "pkg/app", module + "cmd/", module + "internal/multichain"}
	fset := token.NewFileSet()
	repo := filepath.Join("..", "..")

	root := filepath.Join(repo, "pkg", "chains", "capabilities")
	found := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		found++
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			for _, bad := range forbidden {
				if strings.HasPrefix(p, bad) {
					t.Errorf("%s imports %s: a capability is chain-neutral", path, p)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Fatal("no capability sources found")
	}

	for _, dir := range []string{"pkg", "internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(repo, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(repo, path)
			rel = filepath.ToSlash(rel)
			if strings.HasPrefix(rel, "pkg/chains/") || strings.Contains(rel, "/testdata/") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range f.Imports {
				if p, _ := strconv.Unquote(imp.Path.Value); strings.HasPrefix(p, capabilities) {
					t.Errorf("%s imports capability %s: only chain profiles link capabilities", rel, p)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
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
