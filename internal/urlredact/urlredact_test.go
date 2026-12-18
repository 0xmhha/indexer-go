package urlredact_test

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/urlredact"
)

func TestURL(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"credentials path query", "https://user:secret@rpc.example/v2/api_key_123?token=x", "https://rpc.example"},
		{"port kept", "wss://rpc.example:8546/ws/abc", "wss://rpc.example:8546"},
		{"plain", "http://127.0.0.1:8501", "http://127.0.0.1:8501"},
		{"empty", "", "<redacted>"},
		{"no host", "/just/a/path?key=abc", "<redacted>"},
		{"unparsable", "http://[::1", "<redacted>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := urlredact.URL(tc.in)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, "secret")
			assert.NotContains(t, got, "api_key_123")
		})
	}
}

func TestErrorRedactsURLErrorAndKeepsChain(t *testing.T) {
	cause := errors.New("connection refused")
	raw := "https://user:secret@rpc.example/v2/api_key_123?token=x"
	err := fmt.Errorf("dial: %w", &url.Error{Op: "Post", URL: raw, Err: cause})

	got := urlredact.Error(err)
	require.Error(t, got)
	assert.False(t, strings.Contains(got.Error(), "secret"), got.Error())
	assert.False(t, strings.Contains(got.Error(), "api_key_123"), got.Error())
	assert.Contains(t, got.Error(), "https://rpc.example")
	assert.ErrorIs(t, got, cause)

	var ue *url.Error
	require.ErrorAs(t, got, &ue)
	assert.Equal(t, "https://rpc.example", ue.URL)

	assert.NoError(t, urlredact.Error(nil))
	plain := errors.New("plain")
	assert.Equal(t, plain, urlredact.Error(plain))
}
