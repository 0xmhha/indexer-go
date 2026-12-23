package verification

import (
	"context"
	"errors"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/internal/verifier"
)

// What a client reads when the failure is not about its request.
const (
	msgNodeUnreadable = "the node could not be read, retry later"
	msgInternal       = "internal error"
)

// requestErrors are the failures about the request whose text a client reads:
// what is wrong with the source, the compiler version or a limit. A failure
// that is not listed here, or a *compiler.SourceError, answers a fixed message.
var requestErrors = []error{
	verifier.ErrBytecodeMismatch,
	verifier.ErrNoDeployedCode,
	verifier.ErrInvalidConstructorArgs,
	compiler.ErrEmptySource,
	compiler.ErrEmptyVersion,
	compiler.ErrInvalidVersion,
	compiler.ErrUnsupportedVersion,
	compiler.ErrVersionNotListed,
	compiler.ErrVersionNotAllowed,
	compiler.ErrNotInstalled,
	compiler.ErrAmbiguousVersion,
	compiler.ErrInvalidEVMVersion,
	compiler.ErrInvalidOptimizationRuns,
	compiler.ErrContractNotFound,
	compiler.ErrAmbiguousContract,
	compiler.ErrTimeout,
}

// PublicCause is what a client reads of a failure of the verifier. Every text
// of a failure reaches a client only through it.
func PublicCause(err error) string {
	// An ended context answers its own fixed text, whatever wraps it.
	for _, ended := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, ended) {
			return ended.Error()
		}
	}
	var node *verifier.NodeError
	if errors.As(err, &node) {
		return msgNodeUnreadable
	}
	var source *compiler.SourceError
	if errors.As(err, &source) {
		return err.Error()
	}
	for _, listed := range requestErrors {
		if errors.Is(err, listed) {
			return err.Error()
		}
	}
	return msgInternal
}

// LogError is what the server logs of a failed verification: the cause a
// client does not read, with node URLs reduced to scheme and host.
func LogError(err error) error {
	if cause := errors.Unwrap(err); cause != nil {
		err = cause
	}
	return urlredact.Error(err)
}
