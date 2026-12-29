// Package recovered turns a panic into an error. It is for goroutines that no
// request's recovery covers and that work on one piece of work: a block, a
// request, a connection, a stored item. A panic there ends as an error of that
// work, and the goroutine that owns it logs the stack and goes on as it does
// after any error.
package recovered

import (
	"errors"
	"fmt"
	"runtime/debug"

	"go.uber.org/zap"
)

// PanicError is a recovered panic.
type PanicError struct {
	Value any
	// Stack is the stack of the goroutine that panicked. It is not part of
	// the message, so only the place that handles the error logs it.
	Stack []byte
}

// Error implements error.
func (e *PanicError) Error() string { return fmt.Sprintf("panic: %v", e.Value) }

// Call runs fn and returns its error, or a *PanicError if it panics.
func Call(fn func() error) (err error) {
	defer To(&err)
	return fn()
}

// To sets *err to a *PanicError if the function that deferred it panics. It
// must be deferred directly. It is Call without a closure, for what runs too
// often to allocate one.
func To(err *error) {
	if r := recover(); r != nil {
		*err = &PanicError{Value: r, Stack: debug.Stack()}
	}
}

// Stack is the log field with the stack of a recovered panic, and no field for
// any other error.
func Stack(err error) zap.Field {
	var panicked *PanicError
	if errors.As(err, &panicked) {
		return zap.ByteString("stack", panicked.Stack)
	}
	return zap.Skip()
}
