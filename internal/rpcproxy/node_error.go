package rpcproxy

import (
	"context"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/rpc"

	"github.com/0xmhha/indexer-go/internal/urlredact"
)

// nodeFailureText is what callers are told when the node could not be read.
const nodeFailureText = "the node could not be read, retry later"

// NodeError is a node call that got no usable answer. Its text is fixed;
// the cause, which describes the node's connection, stays reachable through
// errors.Is and errors.As and is logged with LogError.
type NodeError struct{ cause error }

// Error returns the fixed text.
func (e *NodeError) Error() string { return nodeFailureText }

// Unwrap returns the cause.
func (e *NodeError) Unwrap() error { return e.cause }

// FixedText tells publicerror that Error is what a client reads.
func (e *NodeError) FixedText() {}

// PublicError returns the error of a node call as it may be answered to a
// client. Only what is listed here keeps its text: a JSON-RPC error the node
// answered, not-found, an ended context and the proxy's own refusals. Every
// other error becomes a NodeError. The comparisons with the context errors
// are exact, because a transport error that wraps one carries its own text.
func PublicError(err error) error {
	var (
		answered rpc.Error
		refused  *ProxyError
		failed   *NodeError
	)
	switch {
	case err == nil,
		err == context.Canceled, err == context.DeadlineExceeded,
		errors.Is(err, ethereum.NotFound),
		errors.As(err, &answered), errors.As(err, &refused), errors.As(err, &failed):
		return err
	default:
		return &NodeError{cause: err}
	}
}

// LogError returns err as it is logged: a NodeError with its cause, node
// URLs reduced to scheme and host, and every other error unchanged.
func LogError(err error) error {
	var failed *NodeError
	if !errors.As(err, &failed) {
		return err
	}
	return fmt.Errorf("%w: %w", err, urlredact.Error(failed.cause))
}
