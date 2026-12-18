package rpcpool

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// authNode answers eth_blockNumber (or the given status) and keeps the
// Authorization header of its last request.
type authNode struct {
	mu     sync.Mutex
	auth   string
	seen   bool
	status int
	srv    *httptest.Server
}

func newAuthNode(t *testing.T, status int) *authNode {
	n := &authNode{status: status}
	n.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.mu.Lock()
		n.auth, n.seen = r.Header.Get("Authorization"), true
		n.mu.Unlock()
		if n.status != 0 {
			w.WriteHeader(n.status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":"0x1"}`)
	}))
	t.Cleanup(n.srv.Close)
	return n
}

func (n *authNode) got() (string, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.auth, n.seen
}

func withUser(base, userinfo string) string {
	return strings.Replace(base, "http://", "http://"+userinfo+"@", 1)
}

func basic(user, pass string) string {
	r, _ := http.NewRequest(http.MethodGet, "http://x", nil)
	r.SetBasicAuth(user, pass)
	return r.Header.Get("Authorization")
}

func TestPrimaryUserinfoSendsBasicAuth(t *testing.T) {
	n := newAuthNode(t, 0)
	p, err := New(Config{Endpoints: []string{withUser(n.srv.URL, "alice:fake-pass")}})
	require.NoError(t, err)
	_, err = call(t, p)
	require.NoError(t, err)
	got, _ := n.got()
	assert.Equal(t, basic("alice", "fake-pass"), got)
}

func TestFallbackUsesItsOwnCredentials(t *testing.T) {
	primary := newAuthNode(t, 503)
	fallback := newAuthNode(t, 0)
	p, err := New(Config{Endpoints: []string{withUser(primary.srv.URL, "alice:primary-pass"), withUser(fallback.srv.URL, "bob:fallback-pass")}})
	require.NoError(t, err)
	_, err = call(t, p)
	require.NoError(t, err)
	got, _ := primary.got()
	assert.Equal(t, basic("alice", "primary-pass"), got)
	got, seen := fallback.got()
	require.True(t, seen, "the fallback answered")
	assert.Equal(t, basic("bob", "fallback-pass"), got)
}

func TestFallbackWithoutUserinfoGetsNoAuthorization(t *testing.T) {
	primary := newAuthNode(t, 503)
	fallback := newAuthNode(t, 0)
	p, err := New(Config{Endpoints: []string{withUser(primary.srv.URL, "alice:primary-pass"), fallback.srv.URL}})
	require.NoError(t, err)
	_, err = call(t, p)
	require.NoError(t, err)
	got, seen := fallback.got()
	require.True(t, seen, "the fallback answered")
	assert.Empty(t, got, "the primary's credentials are not sent to a fallback")
}

func TestUserinfoStaysOutOfErrorsAndLogs(t *testing.T) {
	n := newAuthNode(t, 503)
	core, logs := observer.New(zap.DebugLevel)
	p, err := New(Config{Endpoints: []string{withUser(n.srv.URL, "alice:fake-pass") + "/v2/key_123"}, Logger: zap.New(core)})
	require.NoError(t, err)
	_, callErr := call(t, p)
	require.Error(t, callErr)
	all := callErr.Error()
	for _, e := range logs.All() {
		all += " " + e.Message
		for _, f := range e.Context {
			all += " " + f.String + fmt.Sprint(f.Interface)
		}
	}
	for _, st := range p.Status() {
		all += " " + st.URL
	}
	assert.NotContains(t, all, "fake-pass")
	assert.NotContains(t, all, "alice")
	assert.NotContains(t, all, "key_123")

	_, err = New(Config{Endpoints: []string{"ftp://alice:fake-pass@host/v2/key_123"}})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "fake-pass")
	assert.NotContains(t, err.Error(), "key_123")
}
