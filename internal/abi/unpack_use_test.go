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

// TestABIDataIsDecodedHere: production code decodes ABI data with Unpack and
// UnpackIntoMap of this package, which bound what the abi package allocates.
func TestABIDataIsDecodedHere(t *testing.T) {
	const root = "../.."
	decodes := regexp.MustCompile(`\.Unpack(Values|IntoMap|IntoInterface)?\(`)
	here := regexp.MustCompile(`\babidata\.Unpack(IntoMap)?\(`)
	files := 0
	for _, dir := range []string{"cmd", "internal", "pkg", "x"} {
		require.NoError(t, filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			if strings.HasSuffix(filepath.ToSlash(path), "internal/abi/unpack.go") {
				return nil
			}
			src, err := os.ReadFile(path) // #nosec G304 -- the repository's own files
			if err != nil {
				return err
			}
			files++
			assert.NotRegexp(t, decodes, here.ReplaceAllString(string(src), ""), path)
			return nil
		}))
	}
	require.Greater(t, files, 300)
}
