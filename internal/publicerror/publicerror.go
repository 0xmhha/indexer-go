// Package publicerror decides what a client reads of an error. A failure of
// the store or of another part of the server answers a fixed text, because its
// own text names hosts, users, paths, tables or statements; the server logs
// it. Texts written in this module stay as they are.
package publicerror

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/ethereum/go-ethereum/rpc"
	"github.com/graphql-go/graphql/gqlerrors"

	"github.com/0xmhha/indexer-go/internal/urlredact"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Internal is what a client reads of a refused error.
const Internal = "internal error"

const (
	module  = "github.com/0xmhha/indexer-go"
	graphQL = "github.com/graphql-go/graphql/gqlerrors"
	nodeRPC = "github.com/ethereum/go-ethereum/rpc"
	// maxDepth bounds the walk of a chain; a longer one is refused.
	maxDepth = 64
)

// fixedText is an error whose Error method is written for clients whatever
// its cause is, so the chain below it is not examined.
type fixedText interface{ FixedText() }

// inputError is a failure to read what the caller sent.
type inputError struct{ err error }

func (e *inputError) Error() string { return e.err.Error() }

// Unwrap returns the parser's error.
func (e *inputError) Unwrap() error { return e.err }

// FixedText keeps the parser's text: it describes the caller's own input.
func (e *inputError) FixedText() {}

// Input marks err as the failure of a parser of another library over the
// caller's own input, so that the caller reads it. Use it only where nothing
// but the input can make err: never around a stored value or a remote answer.
func Input(err error) error {
	if err == nil {
		return nil
	}
	return &inputError{err: err}
}

// describedError is a failure with a text of ours in place of its cause's.
type describedError struct {
	text  string
	cause error
}

func (e *describedError) Error() string { return e.text }

// Unwrap returns the cause.
func (e *describedError) Unwrap() error { return e.cause }

// FixedText keeps the text given to Described.
func (e *describedError) FixedText() {}

// Described returns an error that clients read as text and whose cause stays
// reachable for errors.Is and for the log. The text must be safe to read.
func Described(text string, cause error) error {
	return &describedError{text: text, cause: cause}
}

// Text returns what a client reads of err: its own text, or Internal.
func Text(err error) string {
	switch {
	case err == nil:
		return ""
	case Allowed(err):
		return err.Error()
	default:
		return Internal
	}
}

// Allowed reports whether a client may read the text of err: every error of
// its chain is of a kind listed in allowedType, or is one with a fixed text.
// A store failure, a stored value that cannot be decoded and an error type of
// any other package are refused. An errors.New or fmt.Errorf value shows no
// package: another library's is refused only for a refused cause it wraps, so
// what a driver returns must be marked where it is received.
func Allowed(err error) bool { return allowed(err, 0) }

func allowed(err error, depth int) bool {
	if depth > maxDepth {
		return false
	}
	switch e := err.(type) {
	case nil:
		return true
	case fixedText:
		return true
	case *port.StoreError, *model.DecodeError:
		return false
	case *gqlerrors.Error:
		return allowed(e.OriginalError, depth+1)
	case gqlerrors.FormattedError:
		return allowed(e.OriginalError(), depth+1)
	}
	if !allowedType(err) {
		return false
	}
	switch e := err.(type) {
	case interface{ Unwrap() error }:
		return allowed(e.Unwrap(), depth+1)
	case interface{ Unwrap() []error }:
		for _, inner := range e.Unwrap() {
			if !allowed(inner, depth+1) {
				return false
			}
		}
	}
	return true
}

// allowedType lists the packages whose error types a client may read, so that
// the type of a new dependency is refused until it is listed.
func allowedType(err error) bool {
	t := reflect.TypeOf(err)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch pkg := t.PkgPath(); pkg {
	case "errors", "fmt", "context", "strconv", graphQL, module:
		return true
	case nodeRPC:
		// What the node answered; a transport error carries its body.
		_, answered := err.(rpc.Error)
		return answered
	default:
		return strings.HasPrefix(pkg, module+"/")
	}
}

// Log returns err as the server logs it: with the cause below a fixed text,
// and URLs reduced to scheme and host.
func Log(err error) error {
	if err == nil {
		return nil
	}
	var fixed fixedText
	if errors.As(err, &fixed) {
		if wrapper, ok := fixed.(interface {
			error
			Unwrap() error
		}); ok && wrapper.Unwrap() != nil && wrapper.Error() != wrapper.Unwrap().Error() {
			return fmt.Errorf("%w: %w", err, urlredact.Error(wrapper.Unwrap()))
		}
	}
	return urlredact.Error(err)
}
