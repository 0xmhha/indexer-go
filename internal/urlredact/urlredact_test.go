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

// TestErrorRedactsNestedURLs: a *url.Error caused by another one (a redirect,
// a proxy) has both URLs reduced to scheme and host.
func TestErrorRedactsNestedURLs(t *testing.T) {
	cause := errors.New("cause")
	inner := &url.Error{Op: "parse", URL: "http://second.invalid/placeholder-second?q=1", Err: cause}
	outer := &url.Error{Op: "Post", URL: "http://first.invalid/placeholder-first", Err: fmt.Errorf("redirect: %w", inner)}
	got := urlredact.Error(fmt.Errorf("call: %w", outer))
	want := `call: Post "http://first.invalid": redirect: parse "http://second.invalid": cause`
	if got.Error() != want {
		t.Errorf("Error() = %q, want %q", got.Error(), want)
	}
	if !errors.Is(got, cause) {
		t.Error("cause not reachable")
	}
	for err := got; err != nil; err = errors.Unwrap(err) {
		if strings.Contains(err.Error(), "placeholder") {
			t.Errorf("chain keeps a path: %q", err)
		}
	}
}
