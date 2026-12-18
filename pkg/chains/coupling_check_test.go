package chains_test

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	modulePath = "github.com/0xmhha/indexer-go/"
	profiles   = modulePath + "pkg/chains/"
	// capabilityPath is the import prefix of the capabilities shared by
	// chain profiles.
	capabilityPath = profiles + "capabilities/"
)

// repoRoot is the repository root seen from this package's directory.
var repoRoot = filepath.Join("..", "..")

// walkProductionImports calls visit with the repository-relative path and
// the import paths of every production Go file under dir (relative to
// repo). Test files are skipped, and so is testdata when
// skipTestdata is set.
func walkProductionImports(repo, dir string, skipTestdata bool, visit func(rel string, imports []string)) error {
	fset := token.NewFileSet()
	return filepath.WalkDir(filepath.Join(repo, dir), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, relErr := filepath.Rel(repo, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if skipTestdata && strings.Contains(rel, "/testdata/") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		imports := make([]string, 0, len(f.Imports))
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			imports = append(imports, p)
		}
		visit(rel, imports)
		return nil
	})
}

// neutralProfileViolations lists the imports of a chain profile
// (pkg/chains/<profile>) from the chain-neutral directories. dirs are
// relative to repo/pkg.
func neutralProfileViolations(repo string, dirs []string) ([]string, error) {
	var out []string
	for _, dir := range dirs {
		err := walkProductionImports(repo, filepath.Join("pkg", dir), false, func(rel string, imports []string) {
			for _, imp := range imports {
				if strings.HasPrefix(imp, profiles) {
					out = append(out, rel+" imports chain profile "+imp)
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// chainLinkViolations lists imports of x/<chain> code from anywhere but the
// chain itself.
func chainLinkViolations(repo string) ([]string, error) {
	var out []string
	for _, dir := range []string{"pkg", "internal", "cmd", "x"} {
		err := walkProductionImports(repo, dir, true, func(rel string, imports []string) {
			own := ""
			if parts := strings.Split(rel, "/"); parts[0] == "x" {
				own = "x/" + parts[1]
			}
			for _, imp := range imports {
				target, ok := strings.CutPrefix(imp, modulePath)
				if !ok || !strings.HasPrefix(target, "x/") {
					continue
				}
				chain := "x/" + strings.Split(target, "/")[1]
				switch {
				case own == "":
					out = append(out, rel+" imports "+imp+": only x/<chain> code and tests link chains in")
				case chain != own:
					out = append(out, rel+" imports "+imp+": chains do not import each other")
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// capabilityViolations checks both directions of the capability boundary:
// capabilities import no chain, profile or wiring code, and only chain
// profiles import capabilities.
func capabilityViolations(repo string) ([]string, error) {
	forbidden := []string{modulePath + "x/", modulePath + "pkg/app", modulePath + "cmd/", modulePath + "internal/multichain"}
	var out []string
	found := 0
	err := walkProductionImports(repo, filepath.Join("pkg", "chains", "capabilities"), false, func(rel string, imports []string) {
		found++
		for _, imp := range imports {
			for _, bad := range forbidden {
				if strings.HasPrefix(imp, bad) {
					out = append(out, rel+" imports "+imp+": a capability is chain-neutral")
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if found == 0 {
		return nil, errors.New("no capability sources found")
	}
	for _, dir := range []string{"pkg", "internal", "cmd"} {
		err := walkProductionImports(repo, dir, true, func(rel string, imports []string) {
			if strings.HasPrefix(rel, "pkg/chains/") {
				return
			}
			for _, imp := range imports {
				if strings.HasPrefix(imp, capabilityPath) {
					out = append(out, rel+" imports capability "+imp+": only chain profiles link capabilities")
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
