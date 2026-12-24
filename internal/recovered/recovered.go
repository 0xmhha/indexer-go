// Package recovered turns a panic into an error. The block pipeline uses it
// on the goroutines that fetch, decode and prepare blocks, so that a panic
// there ends as an error of that block: the goroutine that owns the block
// logs the stack and applies its usual retry.
package recovered

import (
	"fmt"
	"runtime/debug"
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
	defer func() {
		if r := recover(); r != nil {
			err = &PanicError{Value: r, Stack: debug.Stack()}
		}
	}()
	return fn()
}
