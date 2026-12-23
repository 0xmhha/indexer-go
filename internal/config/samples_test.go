package config

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/0xmhha/indexer-go/pkg/window"
	"github.com/stretchr/testify/require"
)

// windowLayoutSample is the sample that is a window_storage section on its
// own, not a configuration file.
const windowLayoutSample = "window-storage.yaml"

var placeholder = regexp.MustCompile(`"UNCONFIRMED_[A-Z_]+"`)

// placeholderValues stand in for the values a testnet draft leaves for the
// operator to verify, by the placeholder's suffix.
var placeholderValues = map[string]string{
	"START_HEIGHT":     "101",
	"FINALIZED_HEIGHT": "100",
	"FINALIZED_HASH":   `"0x` + strings.Repeat("1", 64) + `"`,
	"FORK_HASH":        `"01020304"`,
	"FORK_NEXT":        "0",
	"ENODE":            `"enode://` + strings.Repeat("1", 128) + `@127.0.0.1:30303"`,
}

// TestRepositorySamplesLoad: every sample configuration of the repository
// decodes without unknown keys, validates and reports no unsupported setting.
// Testnet drafts are checked with their placeholders filled in.
func TestRepositorySamplesLoad(t *testing.T) {
	var files []string
	for _, pattern := range []string{"config.example.yaml", "configs/*.yaml", "docs/examples/*.yaml", "docs/examples/*/*.yaml"} {
		matches, err := filepath.Glob(filepath.Join("..", "..", pattern))
		require.NoError(t, err)
		require.NotEmpty(t, matches, pattern)
		files = append(files, matches...)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			if filepath.Base(file) == windowLayoutSample {
				_, err := window.ReadLayout(strings.NewReader(string(data)))
				require.NoError(t, err)
				return
			}
			if strings.HasSuffix(file, ".draft.yaml") {
				// The deployment hands the DSN over outside the file.
				t.Setenv("INDEXER_DB_POSTGRES_DSN", "host=127.0.0.1 dbname=indexer")
				data = placeholder.ReplaceAllFunc(data, func(token []byte) []byte {
					for suffix, value := range placeholderValues {
						if strings.HasSuffix(string(token), suffix+`"`) {
							return []byte(value)
						}
					}
					return token
				})
			}
			cfg, err := Load(writeConfig(t, string(data)))
			require.NoError(t, err)
			require.Empty(t, cfg.UnsupportedSettings())
		})
	}
}
