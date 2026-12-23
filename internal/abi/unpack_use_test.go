package abi

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestABIDataIsDecodedHere: production code parses ABI text and decodes ABI
// data with this package, which bounds what the abi package allocates.
func TestABIDataIsDecodedHere(t *testing.T) {
	const root = "../.."
	uses := regexp.MustCompile(`\.Unpack(Values|IntoMap|IntoInterface)?\(|\babi\.(JSON|NewType)\(`)
	here := regexp.MustCompile(`\b(abidata|call)\.Unpack(IntoMap)?\(`)
	files := 0
	for _, dir := range []string{"cmd", "internal", "pkg", "x"} {
		require.NoError(t, filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			switch slashed := filepath.ToSlash(path); {
			case strings.Contains(slashed, "/internal/abi/"), strings.Contains(slashed, "/pkg/testchain/"):
				return nil
			}
			src, err := os.ReadFile(path) // #nosec G304 -- the repository's own files
			if err != nil {
				return err
			}
			files++
			assert.Empty(t, uses.FindString(here.ReplaceAllString(string(src), "")), path)
			return nil
		}))
	}
	require.Greater(t, files, 300)
}
