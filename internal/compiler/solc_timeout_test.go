package compiler

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	slowSolcScript    = "#!/bin/sh\nexec sleep 30\n"
	timeoutTestSource = "pragma solidity ^0.8.0; contract A {}"
	timeoutStdJSON    = `{"language":"Solidity","sources":{"a.sol":{"content":"contract A {}"}}}`
	maxElapsed        = 3 * time.Second
)

// newSlowSolc returns a compiler whose solc binary sleeps far longer than
// MaxCompilationTime (1 second).
func newSlowSolc(t *testing.T) *SolcCompiler {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in for solc is not supported on windows")
	}
	sc := &SolcCompiler{config: &Config{BinDir: t.TempDir(), MaxCompilationTime: 1}}
	require.NoError(t, os.WriteFile(sc.getCompilerPath("0.8.20"), []byte(slowSolcScript), 0o755))
	return sc
}

func TestCompileEnforcesMaxCompilationTime(t *testing.T) {
	tests := []struct {
		name   string
		source string
		parent func() (context.Context, context.CancelFunc)
		limit  time.Duration
	}{
		{"single source, no caller deadline", timeoutTestSource, func() (context.Context, context.CancelFunc) {
			return context.Background(), func() {}
		}, maxElapsed},
		{"standard json, no caller deadline", timeoutStdJSON, func() (context.Context, context.CancelFunc) {
			return context.Background(), func() {}
		}, maxElapsed},
		{"caller deadline shorter than max", timeoutTestSource, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 300*time.Millisecond)
		}, 900 * time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := newSlowSolc(t)
			parent, cancel := tt.parent()
			defer cancel()

			start := time.Now()
			_, err := sc.Compile(context.Background(), &CompilationOptions{
				SourceCode:      tt.source,
				CompilerVersion: "0.8.20",
				Timeout:         parent,
			})
			elapsed := time.Since(start)

			assert.ErrorIs(t, err, ErrTimeout)
			assert.Less(t, elapsed, tt.limit)
		})
	}
}
