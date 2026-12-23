package rpcproxy

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"github.com/ethereum/go-ethereum"
	"github.com/stretchr/testify/assert"
)

// TestPublicError: only the listed errors keep their text; the others keep
// their cause for errors.Is and the log.
func TestPublicError(t *testing.T) {
	for _, kept := range []error{nil, context.Canceled, context.DeadlineExceeded, ethereum.NotFound, ErrRateLimited, ErrCircuitOpen} {
		assert.Equal(t, kept, PublicError(kept))
		assert.Equal(t, kept, LogError(kept))
	}

	cause := &url.Error{Op: "Post", URL: "http://node.invalid/placeholder-path", Err: context.DeadlineExceeded}
	public := fmt.Errorf("failed to get code: %w", PublicError(cause))
	assert.EqualError(t, public, "failed to get code: "+nodeFailureText)
	assert.ErrorIs(t, public, context.DeadlineExceeded)
	var reached *url.Error
	assert.True(t, errors.As(public, &reached))
	assert.Equal(t, PublicError(public), public, "a classified error is not wrapped again")
	assert.EqualError(t, LogError(public),
		"failed to get code: "+nodeFailureText+`: Post "http://node.invalid": context deadline exceeded`)
}
