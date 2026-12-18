package chains_test

import (
	"bufio"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

var updateIdentifierLimits = flag.Bool("update", false, "rewrite testdata/chain-identifiers.txt")

const identifierLimits = "testdata/chain-identifiers.txt"

// chainSpecific matches identifiers and string literals that name
// StableNet (go-stablenet) concepts: its consensus, transaction type, fee
// rules, system contracts and their governance. Other chains are matched
// by whole word (chainWords).
var chainSpecific = regexp.MustCompile(`(?i)wbft|istanbul|stablenet|stableone|stable_one|feedelegat|feepayer|fee_payer|anzeon|systemcontract|system_contract|syscontract|nativecoin|govminter|govvalidator|govmaster|govcouncil|accountmanager|blacklist|epochinfo|gastip`)

// standardNames are Ethereum names that contain a chain-specific word:
// GasTipCap is the EIP-1559 priority fee cap, not StableNet's gas tip,
// "istanbul" alone is the Ethereum hard fork solc names in --evm-version
// (compound names such as IstanbulExtra still count), and the EIP-4788
// parent beacon block root and beacon roots contract are Ethereum's, not a
// chain's. Both checks (chainSpecific and chainWords) ignore them.
var standardNames = regexp.MustCompile(`(?i)gastipcap|^istanbul$|parent_?beacon_?(block_?)?root|beacon_?roots`)

// chainWords are chain names too short or too common to match as a
// substring ("arc" is inside "search" and "archive"). They count only as a
// whole word: a camelCase or snake_case part of an identifier, or a word of
// a string.
var chainWords = map[string]bool{"arc": true, "wemix": true, "beacon": true}

// isChainSpecific reports whether a name or string names a chain-specific
// concept.
func isChainSpecific(s string) bool {
	s = standardNames.ReplaceAllString(s, " ")
	if chainSpecific.MatchString(s) {
		return true
	}
	for _, w := range words(s) {
		if chainWords[w] {
			return true
		}
	}
	return false
}

// words splits s at every non-alphanumeric character and at camelCase
// boundaries (fooBar, ARCConfig), and lowercases the parts.
func words(s string) []string {
	var out []string
	rs := []rune(s)
	start := 0
	flush := func(end int) {
		if end > start {
			out = append(out, strings.ToLower(string(rs[start:end])))
		}
	}
	for i, r := range rs {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush(i)
			start = i + 1
			continue
		}
		if i == start {
			continue
		}
		prev := rs[i-1]
		upperAfterLower := unicode.IsUpper(r) && (unicode.IsLower(prev) || unicode.IsDigit(prev))
		endOfAcronym := unicode.IsUpper(prev) && unicode.IsUpper(r) && i+1 < len(rs) && unicode.IsLower(rs[i+1])
		if upperAfterLower || endOfAcronym {
			flush(i)
			start = i
		}
	}
	flush(len(rs))
	return out
}

// TestChainIdentifierLimits counts chain-specific identifiers and strings
// in the production code of every package outside x/<chain>/,
// pkg/chains/<profile>/ and examples/chainprofile/ and
// requires each count to equal its recorded limit: code that names a chain
// must move into the chain's package, behind a registry or interface the
// upper layers depend on (refactoring of chain-specific code, S0). When a
// count drops, lower the limit (run with -update).
func TestChainIdentifierLimits(t *testing.T) {
	root := filepath.Join("..", "..")
	counts := map[string]int{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch {
			case strings.HasPrefix(rel, ".") && rel != ".",
				rel == "tools", rel == "docs", rel == "e2e",
				rel == "pkg/testchain", rel == "x", d.Name() == "testdata",
				rel == "examples/chainprofile",                                        // a chain profile in its own module, like x/<chain>
				strings.HasPrefix(rel, "pkg/chains/") && strings.Count(rel, "/") >= 2: // pkg/chains/<chain>/...
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(filepath.Dir(rel))
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if isChainSpecific(x.Name) {
					counts[pkg]++
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING {
					if s, err := strconv.Unquote(x.Value); err == nil && isChainSpecific(s) {
						counts[pkg]++
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if *updateIdentifierLimits {
		var pkgs []string
		for p := range counts {
			pkgs = append(pkgs, p)
		}
		sort.Strings(pkgs)
		var b strings.Builder
		b.WriteString("# Chain-specific identifiers and strings per package outside x/<chain>/, pkg/chains/<profile>/ and examples/chainprofile/ (TestChainIdentifierLimits).\n")
		for _, p := range pkgs {
			fmt.Fprintf(&b, "%s %d\n", p, counts[p])
		}
		if err := os.WriteFile(identifierLimits, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	limits := map[string]int{}
	f, err := os.Open(identifierLimits)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var p string
		var n int
		if _, err := fmt.Sscan(line, &p, &n); err != nil {
			t.Fatalf("bad line %q", line)
		}
		limits[p] = n
	}
	for p, n := range counts {
		switch limit := limits[p]; {
		case n > limit:
			t.Errorf("%s: %d chain-specific names, limit %d: move chain-specific code into x/<chain>/", p, n, limit)
		case n < limit:
			t.Errorf("%s: %d chain-specific names, below limit %d: lower the limit (go test ./pkg/chains -run TestChainIdentifierLimits -update)", p, n, limit)
		}
	}
	for p, limit := range limits {
		if _, ok := counts[p]; !ok && limit > 0 {
			t.Errorf("%s: no chain-specific names left, below limit %d: lower the limit (-update)", p, limit)
		}
	}
}
