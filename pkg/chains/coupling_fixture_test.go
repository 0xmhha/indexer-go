package chains_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeFixture writes files (slash paths relative to the returned root) and
// returns the root, which has the top-level directories pkg, internal,
// cmd and x. Every file is a Go file that declares package p and
// imports the given paths.
func writeFixture(t *testing.T, files map[string][]string) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"pkg", "internal", "cmd", "x"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for rel, imports := range files {
		var b strings.Builder
		b.WriteString("package p\n")
		for _, imp := range imports {
			b.WriteString("import _ \"" + imp + "\"\n")
		}
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fixtureNeutralDirs creates every chain-neutral directory with one clean
// file, so the check can walk all of them.
func fixtureNeutralDirs(files map[string][]string) map[string][]string {
	for _, dir := range chainNeutral {
		rel := filepath.ToSlash(filepath.Join("pkg", dir, "clean.go"))
		if _, ok := files[rel]; !ok {
			files[rel] = nil
		}
	}
	return files
}

// TestNewNeutralDirectoriesAreChecked: the directories added to the
// chain-neutral list are walked, and an import of a chain profile from any
// of them is reported. Before they were listed, a profile import from them
// went unnoticed.
func TestNewNeutralDirectoriesAreChecked(t *testing.T) {
	added := []string{"execution", "nodefeed", "stream", "declared", "../execwire"}
	for _, dir := range added {
		t.Run(dir, func(t *testing.T) {
			if !slices.Contains(chainNeutral, dir) {
				t.Fatalf("%q is not in chainNeutral", dir)
			}
			bad := filepath.ToSlash(filepath.Join("pkg", dir, "bad.go"))
			root := writeFixture(t, fixtureNeutralDirs(map[string][]string{
				bad: {profiles + "stablenet"},
			}))
			got, err := neutralProfileViolations(root, chainNeutral)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !strings.Contains(got[0], "bad.go imports chain profile "+profiles+"stablenet") {
				t.Fatalf("violations = %q, want the import in %s", got, bad)
			}
		})
	}
}

func TestNeutralCheck(t *testing.T) {
	root := writeFixture(t, fixtureNeutralDirs(map[string][]string{
		"pkg/fetch/ok.go":       {modulePath + "pkg/chains", modulePath + "pkg/core/model"},
		"pkg/chains/other/p.go": {profiles + "stablenet"}, // a profile may import profiles
	}))
	got, err := neutralProfileViolations(root, chainNeutral)
	if err != nil || len(got) != 0 {
		t.Fatalf("clean fixture: violations %q, err %v", got, err)
	}

	root = writeFixture(t, fixtureNeutralDirs(map[string][]string{
		"pkg/fetch/bad.go":          {profiles + "evm"},
		"internal/deep/nest/bad.go": {profiles + "arc"},
	}))
	got, err = neutralProfileViolations(root, chainNeutral)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("violations = %q, want 2", got)
	}

	// A missing directory is an error, not a pass: a renamed package cannot
	// silently leave the list.
	root = writeFixture(t, map[string][]string{"pkg/fetch/ok.go": nil})
	if _, err := neutralProfileViolations(root, []string{"fetch", "gone"}); err == nil {
		t.Fatal("a listed directory that does not exist must fail the check")
	}
}

func TestChainLinkCheck(t *testing.T) {
	const m = modulePath
	root := writeFixture(t, map[string][]string{
		"x/a/a.go":               {m + "x/a/sub", m + "pkg/chains"},
		"x/a/cmd/indexer-a/m.go": {m + "x/a/bundle"},
		"pkg/app/ok.go":          {m + "pkg/chains"},
	})
	got, err := chainLinkViolations(root)
	if err != nil || len(got) != 0 {
		t.Fatalf("clean fixture: violations %q, err %v", got, err)
	}

	root = writeFixture(t, map[string][]string{
		"x/a/a.go":       {m + "x/b/sub"},
		"pkg/app/bad.go": {m + "x/a"},
		"cmd/m/bad.go":   {m + "x/b/bundle"},
		"x/a/b_test.go":  {m + "x/b"}, // tests may link chains in
	})
	got, err = chainLinkViolations(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("violations = %q, want 3", got)
	}
}

func TestCapabilityCheck(t *testing.T) {
	const m = modulePath
	root := writeFixture(t, map[string][]string{
		"pkg/chains/capabilities/wbft/w.go": {m + "pkg/chains", m + "pkg/core/model"},
		"x/stablenet/s.go":                  {capabilityPath + "wbft"},
		"pkg/chains/evm/e.go":               {capabilityPath + "wbft"},
		"pkg/app/ok.go":                     {m + "pkg/chains"},
	})
	got, err := capabilityViolations(root)
	if err != nil || len(got) != 0 {
		t.Fatalf("clean fixture: violations %q, err %v", got, err)
	}

	root = writeFixture(t, map[string][]string{
		"pkg/chains/capabilities/wbft/w.go": {m + "x/stablenet", m + "pkg/app"},
		"pkg/fetch/f.go":                    {capabilityPath + "wbft"},
		"internal/i/i.go":                   {capabilityPath + "wbft"},
	})
	got, err = capabilityViolations(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("violations = %q, want 4", got)
	}

	root = writeFixture(t, map[string][]string{"pkg/app/ok.go": nil})
	if _, err := capabilityViolations(root); err == nil {
		t.Fatal("a repository without capability sources must fail the check")
	}
}
