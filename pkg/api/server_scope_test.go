package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/events"
)

const (
	keyOps   = "ops-key-0123456789abcdef0123"
	keyPlain = "plain-key-0123456789abcdef01"
	keyAgent = "agent-key-0123456789abcdef01"
)

func scopeServer(t *testing.T) *httptest.Server {
	t.Helper()
	cfg := DefaultConfig()
	cfg.EnableGraphQL = true
	cfg.APIKeys = map[string]string{keyOps: "ops", keyPlain: "plain", keyAgent: "agent"}
	cfg.KeyScopes = map[string][]string{"ops": {"ops_admin"}, "agent": {"agent_read"}}
	s, err := NewServerWithOptions(cfg, zap.NewNop(), &mockStorage{}, &ServerOptions{NotificationStreams: notifications.NewStreams(2)})
	require.NoError(t, err)
	s.SetEventBus(events.NewEventBus(8, 8))
	web := httptest.NewServer(s.Router())
	t.Cleanup(web.Close)
	return web
}

func TestSubscribersNeedsOpsAdmin(t *testing.T) {
	web := scopeServer(t)
	tests := []struct {
		name string
		key  string
		want int
	}{
		{"no key", "", http.StatusUnauthorized},
		{"default scopes", keyPlain, http.StatusForbidden},
		{"agent_read", keyAgent, http.StatusForbidden},
		{"ops_admin", keyOps, http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, web.URL+"/subscribers", nil)
			if tc.key != "" {
				req.Header.Set("X-API-Key", tc.key)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			_ = resp.Body.Close()
			assert.Equal(t, tc.want, resp.StatusCode)
			assert.Equal(t, "application/json", resp.Header.Get("Content-Type"))
		})
	}
}

func TestSubscribersWithoutConfiguredKeysIsDenied(t *testing.T) {
	cfg := DefaultConfig()
	cfg.EnableGraphQL = true
	s, err := NewServerWithOptions(cfg, zap.NewNop(), &mockStorage{}, nil)
	require.NoError(t, err)
	s.SetEventBus(events.NewEventBus(8, 8))
	web := httptest.NewServer(s.Router())
	defer web.Close()
	resp, err := http.Get(web.URL + "/subscribers")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestSubscriptionStreamNeedsNotifyWrite(t *testing.T) {
	web := scopeServer(t)
	url := "ws" + strings.TrimPrefix(web.URL, "http") + SubscriptionStreamPath
	_, resp, err := gws.DefaultDialer.Dial(url, http.Header{"X-API-Key": {keyAgent}})
	require.Error(t, err)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	conn, _, err := gws.DefaultDialer.Dial(url, http.Header{"X-API-Key": {keyPlain}})
	require.NoError(t, err, "default scopes include notify_write")
	_ = conn.Close()
}
