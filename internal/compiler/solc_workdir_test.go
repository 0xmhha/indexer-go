package compiler

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// workdirSolcScript stands in for solc: it records the directory it runs in
// and what that directory holds beside the binary, then fails the
// compilation.
const workdirSolcScript = `#!/bin/sh
out=$(dirname "$0")
pwd -P > "$out/pwd"
ls -A > "$out/ls"
exit 1
`

// TestSolcRunsInItsOwnDirectory: solc resolves imports against its working
// directory, so each run gets an empty one, which is removed afterwards; the
// input reaches solc on standard input. The bin directory is
// relative, as the default configuration has it, and must still be found.
func TestSolcRunsInItsOwnDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for solc is not supported on windows")
	}
	tests := []struct {
		name   string
		source string
	}{
		{"single source", timeoutTestSource},
		{"standard json", timeoutStdJSON},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			process := t.TempDir()
			t.Chdir(process)
			require.NoError(t, os.WriteFile("beside.txt", []byte("x"), 0o600))
			sc, err := NewSolcCompiler(&Config{BinDir: "./solc-bin", MaxCompilationTime: 10})
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(sc.getCompilerPath("0.8.20"), []byte(workdirSolcScript), 0o755))

			_, err = sc.Compile(context.Background(), &CompilationOptions{SourceCode: tt.source, CompilerVersion: "0.8.20"})
			require.ErrorIs(t, err, ErrCompilationFailed)

			dir, err := os.ReadFile(filepath.Join("solc-bin", "pwd"))
			require.NoError(t, err, "solc did not run")
			listing, err := os.ReadFile(filepath.Join("solc-bin", "ls"))
			require.NoError(t, err)
			assert.Empty(t, string(listing))

			workdir := strings.TrimSpace(string(dir))
			resolved, err := filepath.EvalSymlinks(process)
			require.NoError(t, err)
			assert.NotEqual(t, resolved, workdir)
			assert.NoDirExists(t, workdir, "the directory is removed after the run")
		})
	}
}

// TestSolcRunsWithRelativeTempDir: with a TMPDIR relative to the process's
// directory the run still gets an absolute directory below it, and leaves
// nothing there.
func TestSolcRunsWithRelativeTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for solc is not supported on windows")
	}
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("tmp", 0o700))
	t.Setenv("TMPDIR", "tmp")
	sc, err := NewSolcCompiler(&Config{BinDir: "./solc-bin", MaxCompilationTime: 10})
	require.NoError(t, err)
	script := `#!/bin/sh
pwd -P > "$(dirname "$0")/pwd"
cat > /dev/null
echo '{"contracts":{"contract.sol":{"A":{"evm":{"deployedBytecode":{"object":"00"}}}}}}'
`
	require.NoError(t, os.WriteFile(sc.getCompilerPath("0.8.20"), []byte(script), 0o755))

	_, err = sc.Compile(context.Background(), &CompilationOptions{SourceCode: timeoutTestSource, CompilerVersion: "0.8.20"})
	require.NoError(t, err)

	dir, err := os.ReadFile(filepath.Join("solc-bin", "pwd"))
	require.NoError(t, err)
	tempRoot, err := filepath.Abs("tmp")
	require.NoError(t, err)
	tempRoot, err = filepath.EvalSymlinks(tempRoot)
	require.NoError(t, err)
	assert.Equal(t, tempRoot, filepath.Dir(strings.TrimSpace(string(dir))))

	workDir, err := newWorkDir()
	require.NoError(t, err)
	assert.True(t, filepath.IsAbs(workDir))
	require.NoError(t, os.Remove(workDir))

	left, err := os.ReadDir("tmp")
	require.NoError(t, err)
	assert.Empty(t, left, "the directory is removed after the run")
}
