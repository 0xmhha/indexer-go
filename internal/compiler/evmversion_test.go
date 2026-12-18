package compiler

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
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
