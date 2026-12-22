package compiler

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCompileReportsEVMVersion runs Compile with a shell script in place of
// solc: the version in the reported metadata wins, and without one it is the
// version the compilation was asked for.
func TestCompileReportsEVMVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for solc is not supported on windows")
	}
	const version = "0.8.20"
	const single = "contract A {}"
	const standard = `{"language":"Yul","sources":{"a.yul":{"content":""}},"settings":{"evmVersion":"london"}}`
	const standardDefault = `{"language":"Yul","sources":{"a.yul":{"content":""}},"settings":{}}`

	tests := []struct {
		name      string
		metadata  string
		source    string
		requested string
		want      string
	}{
		{"0.4.26 default", realMetadata(t, "0.4.26"), single, "", "byzantium"},
		{"0.6.12 default", realMetadata(t, "0.6.12-no-hash"), single, "", "istanbul"},
		{"0.8.30 default", realMetadata(t, "0.8.30"), single, "", "prague"},
		{"reported over requested", realMetadata(t, "0.8.30"), single, "london", "prague"},
		{"no metadata", "", single, "paris", "paris"},
		{"no metadata, nothing requested", "", single, "", ""},
		{"metadata not readable", `{"settings":`, single, "paris", "paris"},
		{"metadata without the version", `{"settings":{}}`, single, "paris", "paris"},
		// A standard json input carries its own settings; the option is not
		// applied to it.
		{"standard json settings", "", standard, "paris", "london"},
		{"standard json default", "", standardDefault, "paris", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, err := json.Marshal(map[string]any{"contracts": map[string]any{"contract.sol": map[string]any{
				"A": map[string]any{"metadata": tt.metadata,
					"evm": map[string]any{"deployedBytecode": map[string]any{"object": "6001"}}},
			}}})
			require.NoError(t, err)
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "out.json"), output, 0o600))
			script := "#!/bin/sh\ncat >/dev/null\ncat \"$(dirname \"$0\")/out.json\"\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "solc-"+version), []byte(script), 0o755))
			solc, err := NewSolcCompiler(&Config{BinDir: dir, MaxCompilationTime: 10})
			require.NoError(t, err)

			result, err := solc.Compile(context.Background(), &CompilationOptions{
				SourceCode: tt.source, CompilerVersion: version, EVMVersion: tt.requested,
			})

			require.NoError(t, err)
			assert.Equal(t, tt.want, result.EVMVersion)
		})
	}
}
