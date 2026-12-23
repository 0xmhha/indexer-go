package compiler

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	standInVersion = "0.8.20"
	// standInScript records the input it is given, prints the prepared
	// streams and exits with the prepared code.
	standInScript = `#!/bin/sh
out=$(dirname "$0")
cat > "$out/stdin"
cat "$out/stderr" >&2
cat "$out/stdout"
exit "$(cat "$out/code")"
`
	oneContractOutput = `{"contracts":{"contract.sol":{"A":{"abi":[{"type":"function","name":"foo"}],` +
		`"metadata":"{\"compiler\":{}}","evm":{"deployedBytecode":{"object":"6001"}}}}}}`
)

// standInSolc is a SolcCompiler whose solc binary is standInScript.
type standInSolc struct {
	*SolcCompiler
}

func newStandInSolc(t *testing.T, stdout, stderr string, code int) standInSolc {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for solc is not supported on windows")
	}
	sc := &SolcCompiler{config: &Config{BinDir: t.TempDir(), MaxCompilationTime: 10}}
	require.NoError(t, os.WriteFile(sc.getCompilerPath(standInVersion), []byte(standInScript), 0o755))
	for name, content := range map[string]string{"stdout": stdout, "stderr": stderr, "code": fmt.Sprint(code)} {
		require.NoError(t, os.WriteFile(filepath.Join(sc.config.BinDir, name), []byte(content), 0o600))
	}
	return standInSolc{sc}
}

// input returns what solc read from its standard input, and whether it ran.
func (s standInSolc) input(t *testing.T) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.config.BinDir, "stdin"))
	if os.IsNotExist(err) {
		return "", false
	}
	require.NoError(t, err)
	return string(data), true
}

func (s standInSolc) compile(opts CompilationOptions) (*CompilationResult, error) {
	opts.CompilerVersion = standInVersion
	if opts.SourceCode == "" {
		opts.SourceCode = timeoutTestSource
	}
	return s.Compile(context.Background(), &opts)
}

func TestCompileWrapsSingleSourceInStandardJson(t *testing.T) {
	const source = "// say \"hi\"\n// <a & b>\ncontract A {\n\tstring s = \"\\n\";\n}\n"
	tests := []struct {
		name     string
		opts     CompilationOptions
		settings string
	}{
		{"optimizer on", CompilationOptions{OptimizationEnabled: true, OptimizationRuns: 1000},
			`{"optimizer":{"enabled":true,"runs":1000}`},
		{"optimizer on with zero runs", CompilationOptions{OptimizationEnabled: true},
			`{"optimizer":{"enabled":true,"runs":0}`},
		{"optimizer off", CompilationOptions{OptimizationRuns: 200},
			`{"optimizer":{"enabled":false}`},
		{"evm version", CompilationOptions{EVMVersion: "paris"},
			`{"optimizer":{"enabled":false},"evmVersion":"paris"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			solc := newStandInSolc(t, oneContractOutput, "", 0)
			opts := tt.opts
			opts.SourceCode = source
			_, err := solc.compile(opts)
			require.NoError(t, err)

			quoted, err := json.Marshal(source)
			require.NoError(t, err)
			want := `{"language":"Solidity","sources":{"contract.sol":{"content":` + string(quoted) + `}},` +
				`"settings":` + tt.settings +
				`,"outputSelection":{"*":{"*":["abi","metadata","evm.deployedBytecode"]}}}}`
			got, ran := solc.input(t)
			require.True(t, ran)
			assert.JSONEq(t, want, got)
		})
	}
}

// Moved from TestParseCompilationOutput: ABI, metadata and code of a single
// source reach the result. A warning on standard error does not spoil it.
func TestCompileSingleSourceWithWarningOnStderr(t *testing.T) {
	solc := newStandInSolc(t, oneContractOutput, "Warning: SPDX license identifier not provided\n", 0)

	result, err := solc.compile(CompilationOptions{ContractName: "A"})

	require.NoError(t, err)
	assert.Equal(t, "6001", result.Bytecode)
	assert.Contains(t, result.ABI, "foo")
	assert.Contains(t, result.Metadata, "compiler")
}

func TestCompileSetsCompilerVersion(t *testing.T) {
	for name, source := range map[string]string{"single source": timeoutTestSource, "standard json": timeoutStdJSON} {
		t.Run(name, func(t *testing.T) {
			solc := newStandInSolc(t, oneContractOutput, "", 0)
			result, err := solc.compile(CompilationOptions{SourceCode: source})
			require.NoError(t, err)
			assert.Equal(t, standInVersion, result.CompilerVersion)
		})
	}
}

func TestCompileSingleSourceImmutableReferences(t *testing.T) {
	solc := newStandInSolc(t, `{"contracts":{"contract.sol":{"A":{"evm":{"deployedBytecode":`+
		`{"object":"6001","immutableReferences":{"42":[{"start":10,"length":32}]}}}}}}}`, "", 0)

	result, err := solc.compile(CompilationOptions{})

	require.NoError(t, err)
	assert.Equal(t, map[string][]ImmutableReference{"42": {{Start: 10, Length: 32}}}, result.ImmutableReferences)
}

// Output without immutableReferences and output with an empty set say
// different things, and the result keeps them apart.
func TestCompileKeepsMissingImmutableReferences(t *testing.T) {
	for name, tt := range map[string]struct {
		member string
		want   map[string][]ImmutableReference
	}{
		"not in the output": {"", nil},
		"empty":             {`,"immutableReferences":{}`, map[string][]ImmutableReference{}},
	} {
		t.Run(name, func(t *testing.T) {
			solc := newStandInSolc(t, `{"contracts":{"contract.sol":{"A":{"evm":{"deployedBytecode":`+
				`{"object":"6001"`+tt.member+`}}}}}}`, "", 0)

			result, err := solc.compile(CompilationOptions{})

			require.NoError(t, err)
			assert.Equal(t, tt.want, result.ImmutableReferences)
		})
	}
}

// outputOf builds solc output from "file:Name" keys and their runtime code.
func outputOf(t *testing.T, code map[string]string) string {
	t.Helper()
	contracts := map[string]map[string]any{}
	for key, object := range code {
		file, name, ok := strings.Cut(key, ":")
		require.True(t, ok)
		if contracts[file] == nil {
			contracts[file] = map[string]any{}
		}
		contracts[file][name] = map[string]any{"evm": map[string]any{"deployedBytecode": map[string]any{"object": object}}}
	}
	data, err := json.Marshal(map[string]any{"contracts": contracts})
	require.NoError(t, err)
	return string(data)
}

func TestCompileSelectsContract(t *testing.T) {
	// The server names a single source contract.sol; standard json names its own.
	single := map[string]string{
		"contract.sol:Context": "", "contract.sol:MyToken": "aa", "contract.sol:Token": "bb",
	}
	oneDeployable := map[string]string{"contract.sol:IERC20": "", "contract.sol:Token": "bb"}
	manyFiles := map[string]string{
		"c.sol:Token": "cc", "a.sol:Token": "aa", "b.sol:Token": "bb", "a.sol:IThing": "",
	}
	// Enough names that an unsorted listing does not pass by chance.
	manyNames := map[string]string{}
	for _, name := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		manyNames["a.sol:"+name] = "aa"
	}
	interfaceFirst := map[string]string{"a.sol:Dup": "", "b.sol:Dup": "bb"}
	tests := []struct {
		name      string
		source    string
		contracts map[string]string
		requested string
		want      string
		errParts  []string
	}{
		{"single: exact name, not a substring", timeoutTestSource, single, "Token", "bb", nil},
		{"single: file part ignored", timeoutTestSource, single, "any/where.sol:Token", "bb", nil},
		{"single: missing name", timeoutTestSource, single, "Missing", "", []string{"Missing"}},
		{"single: part of a name", timeoutTestSource, single, "Toke", "", []string{"Toke"}},
		{"single: empty name, one with runtime code", timeoutTestSource, oneDeployable, "", "bb", nil},
		{"single: empty name, two with runtime code", timeoutTestSource, single, "", "", []string{"MyToken, Token"}},
		{"single: empty name, none with runtime code", timeoutTestSource, map[string]string{"contract.sol:I": ""}, "", "", []string{"runtime code"}},
		{"json: name in several files", timeoutStdJSON, manyFiles, "Token", "aa", nil},
		{"json: file and name", timeoutStdJSON, manyFiles, "b.sol:Token", "bb", nil},
		{"json: wrong file", timeoutStdJSON, manyFiles, "d.sol:Token", "", []string{"d.sol:Token", "a.sol:Token, b.sol:Token, c.sol:Token"}},
		{"json: missing name", timeoutStdJSON, manyFiles, "Missing", "", []string{"Missing"}},
		{"json: missing name does not fall back", timeoutStdJSON, map[string]string{"a.sol:A": "aa"}, "B", "", []string{"B"}},
		{"json: empty name, one with runtime code", timeoutStdJSON, oneDeployable, "", "bb", nil},
		{"json: empty name, several with runtime code", timeoutStdJSON, manyFiles, "", "", []string{"a.sol:Token, b.sol:Token, c.sol:Token"}},
		{"json: listing is sorted", timeoutStdJSON, manyNames, "", "", []string{"A, B, C, D, E, F, G, H"}},
		{"json: same name without runtime code is passed over", timeoutStdJSON, interfaceFirst, "Dup", "bb", nil},
		{"json: named contract has no runtime code", timeoutStdJSON, interfaceFirst, "a.sol:Dup", "", []string{"runtime code", "b.sol:Dup"}},
		{"single: named contract has no runtime code", timeoutTestSource, single, "Context", "", []string{"runtime code"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			solc := newStandInSolc(t, outputOf(t, tt.contracts), "", 0)
			// Map order varies between runs; the choice must not.
			for range 5 {
				result, err := solc.compile(CompilationOptions{SourceCode: tt.source, ContractName: tt.requested})
				if tt.errParts != nil {
					require.Error(t, err)
					for _, part := range tt.errParts {
						assert.Contains(t, err.Error(), part)
					}
					continue
				}
				require.NoError(t, err)
				assert.Equal(t, tt.want, result.Bytecode)
			}
		})
	}
}

func TestCompileOptimizationRuns(t *testing.T) {
	t.Run("ignored when the optimizer is off", func(t *testing.T) {
		for _, runs := range []int{0, -1} {
			solc := newStandInSolc(t, oneContractOutput, "", 0)
			_, err := solc.compile(CompilationOptions{OptimizationRuns: runs})
			require.NoError(t, err)
			got, ran := solc.input(t)
			require.True(t, ran)
			assert.NotContains(t, got, `"runs"`)
		}
	})
	t.Run("negative is refused before solc runs", func(t *testing.T) {
		solc := newStandInSolc(t, oneContractOutput, "", 0)
		_, err := solc.compile(CompilationOptions{OptimizationEnabled: true, OptimizationRuns: -1})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "runs")
		_, ran := solc.input(t)
		assert.False(t, ran)
	})
}

func TestCompileFailureLeavesNoDirectory(t *testing.T) {
	const compileError = `{"errors":[{"severity":"warning","message":"first"},` +
		`{"severity":"error","message":"expected ';'"},{"severity":"error","message":"second"}]}`
	tests := []struct {
		name           string
		stdout, stderr string
		code           int
		want           string
	}{
		{"non-zero exit", "", "cannot start", 1, "cannot start"},
		{"error in output", compileError, "", 0, "compilation failed: expected ';'"},
	}
	sources := map[string]string{"single source": timeoutTestSource, "standard json": timeoutStdJSON}
	for _, tt := range tests {
		for form, source := range sources {
			t.Run(tt.name+", "+form, func(t *testing.T) {
				solc := newStandInSolc(t, tt.stdout, tt.stderr, tt.code)
				tmp := t.TempDir()
				t.Setenv("TMPDIR", tmp)

				_, err := solc.compile(CompilationOptions{SourceCode: source})

				require.ErrorIs(t, err, ErrCompilationFailed)
				assert.Contains(t, err.Error(), tt.want)
				left, err := os.ReadDir(tmp)
				require.NoError(t, err)
				assert.Empty(t, left)
			})
		}
	}
}
