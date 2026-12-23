package verification

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/verifier"
)

func TestPublicCause(t *testing.T) {
	nodeURL := &url.Error{Op: "Post", URL: "http://user@node.invalid/path?q=1", Err: errors.New("refused")}
	wrapped := func(err error) error { return fmt.Errorf("compilation failed: %w", err) }
	// Kept as they are.
	for _, err := range []error{
		wrapped(&compiler.SourceError{Message: "Expected ';'"}),
		fmt.Errorf("%w: missing solc", verifier.ErrBytecodeMismatch),
		verifier.ErrNoDeployedCode,
		wrapped(fmt.Errorf("%w: 0.0.1", compiler.ErrNotInstalled)),
		wrapped(fmt.Errorf("%w: 0.0.1", compiler.ErrVersionNotAllowed)),
		compiler.ErrEmptyVersion,
		wrapped(compiler.ErrTimeout),
	} {
		assert.Equal(t, err.Error(), PublicCause(err))
	}
	// Fixed: what solc could not be run with, and what the server could not read.
	for _, err := range []error{
		fmt.Errorf("%w: fork/exec /srv/solc: no such file", compiler.ErrCompilationFailed),
		fmt.Errorf("%w: resolved path %q is outside", compiler.ErrCompilerNotFound, "/srv/solc"),
		errors.New("failed to create temp directory: /srv/tmp"),
	} {
		assert.Equal(t, "internal error", PublicCause(err))
	}
	assert.Equal(t, "the node could not be read, retry later", PublicCause(&verifier.NodeError{Err: nodeURL}))
	assert.Equal(t, "context canceled", PublicCause(&verifier.NodeError{Err: fmt.Errorf("%w: %w", context.Canceled, nodeURL)}))
	assert.Equal(t, `Post "http://node.invalid": refused`, LogError(&VerifyError{Err: nodeURL}).Error())
}

func TestStartRefusesAnEndedContextEveryTime(t *testing.T) {
	s := newTestService(t, &testStore{}, succeeds, Options{})
	slot, err := s.Reserve(context.Background(), testAddress)
	assert.NoError(t, err)
	defer slot.Release()
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	// A free worker and an ended context are both ready: repeat, so that a
	// random choice between them shows.
	for range 100 {
		if _, err := slot.Start(ended); !assert.ErrorIs(t, err, context.Canceled) {
			return
		}
	}
}
