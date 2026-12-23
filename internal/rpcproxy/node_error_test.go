package rpcproxy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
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

// TestEveryNodeReadAnswersTheFixedText covers the reads whose failure no API
// field shows as an error of its own.
func TestEveryNodeReadAnswersTheFixedText(t *testing.T) {
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "placeholder-body", http.StatusInternalServerError)
	}))
	t.Cleanup(node.Close)
	client, err := rpc.Dial(node.URL)
	require.NoError(t, err)
	t.Cleanup(client.Close)
	p := NewProxy(ethclient.NewClient(client), client, nil, DefaultConfig(), zap.NewNop())
	t.Cleanup(func() { _ = p.Stop() })

	ctx, address := context.Background(), common.Address{1}
	for name, read := range map[string]func() error{
		"failed to get balance": func() error { _, err := p.GetBalance(ctx, &BalanceRequest{Address: address}); return err },
		"failed to get nonce":   func() error { _, err := p.GetNonce(ctx, &NonceRequest{Address: address}); return err },
		"failed to get code":    func() error { _, err := p.GetCode(ctx, &CodeRequest{Address: address}); return err },
		"contract call failed":  func() error { _, err := p.Call(ctx, ethereum.CallMsg{To: &address}, nil); return err },
	} {
		assert.EqualError(t, read(), name+": "+nodeFailureText)
	}
}
