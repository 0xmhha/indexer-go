package compiler

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCompileRejectsUnknownEVMVersion(t *testing.T) {
	tests := []struct {
		name       string
		evmVersion string
		wantReject bool
	}{
		{"semicolon injection", ";id", true},
		{"option lookalike", "--allow-paths", true},
		{"trailing semicolon", "london;", true},
		{"space", " ", true},
		{"embedded space", "london paris", true},
		{"upper case", "London", true},
		{"london", "london", false},
		{"paris", "paris", false},
		{"empty", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := &SolcCompiler{config: &Config{BinDir: t.TempDir(), MaxCompilationTime: 5}}
			_, err := sc.Compile(context.Background(), &CompilationOptions{
				SourceCode:      "pragma solidity ^0.8.0; contract A {}",
				CompilerVersion: "0.8.20",
				EVMVersion:      tt.evmVersion,
			})
			if tt.wantReject {
				assert.ErrorIs(t, err, ErrInvalidEVMVersion)
				return
			}
			// Accepted values go on to the compiler lookup, which fails here
			// because no binary exists.
			assert.NotErrorIs(t, err, ErrInvalidEVMVersion)
			assert.ErrorIs(t, err, ErrCompilerNotFound)
		})
	}
}

func TestNormalizeEVMVersion(t *testing.T) {
	tests := []struct{ input, want string }{
		{"", ""},
		{"   ", ""},
		{"default", ""},
		{" Default ", ""},
		{"paris", "paris"},
		{" London\n", "london"},
		{"TANGERINEWHISTLE", "tangerineWhistle"},
		{"spuriousdragon", "spuriousDragon"},
		{"bogus", "bogus"},
		{"--allow-paths", "--allow-paths"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, NormalizeEVMVersion(tt.input), "input %q", tt.input)
	}
}

func TestCompileIgnoresEVMVersionForStandardJson(t *testing.T) {
	solc := newStandInSolc(t, oneContractOutput, "", 0)

	_, err := solc.compile(CompilationOptions{SourceCode: timeoutStdJSON, EVMVersion: "bogus"})

	require.NoError(t, err)
	got, ran := solc.input(t)
	require.True(t, ran)
	assert.Equal(t, timeoutStdJSON, got, "standard json carries its own settings and is passed as it is")
}
