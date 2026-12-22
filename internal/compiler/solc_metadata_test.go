package compiler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// realMetadata reads the metadata a solc release reported for "contract A {}".
func realMetadata(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "metadata-"+name+".json"))
	require.NoError(t, err)
	return string(data)
}

func TestParseStandardJsonOutputMetadataAppended(t *testing.T) {
	tests := []struct {
		name     string
		metadata string
		want     bool
	}{
		{"0.4.26", realMetadata(t, "0.4.26"), true},
		{"0.6.12 without hash", realMetadata(t, "0.6.12-no-hash"), true},
		{"0.8.30", realMetadata(t, "0.8.30"), true},
		{"0.8.30 via IR", realMetadata(t, "0.8.30-via-ir"), true},
		{"0.8.30 appendCBOR false", realMetadata(t, "0.8.30-no-cbor"), false},
		{"appendCBOR true", `{"settings":{"metadata":{"appendCBOR":true}}}`, true},
		// Yul reports no metadata.
		{"empty", "", false},
		{"broken json", `{"settings":`, false},
		{"not an object", `null`, false},
		{"no settings", `{}`, false},
		{"null settings", `{"settings":null}`, false},
		{"appendCBOR not a bool", `{"settings":{"metadata":{"appendCBOR":"false"}}}`, false},
	}
	sc := &SolcCompiler{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := json.Marshal(map[string]any{"contracts": map[string]any{"a.sol": map[string]any{
				"A": map[string]any{"metadata": tt.metadata,
					"evm": map[string]any{"deployedBytecode": map[string]any{"object": "6001"}}},
			}}})
			require.NoError(t, err)

			result, err := sc.parseStandardJsonOutput(output, "A")

			require.NoError(t, err)
			assert.Equal(t, tt.want, result.MetadataAppended)
		})
	}
}
