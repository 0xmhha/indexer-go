package notifications

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func headerTestHandler(verify bool) *WebhookHandler {
	cfg := DefaultConfig().Webhook
	cfg.AllowPrivateDestinations = true
	cfg.VerifyDestinations = verify
	cfg.Timeout = 5 * time.Second
	return NewWebhookHandler(&cfg, zap.NewNop())
}

func TestWebhookValidateRejectsReservedHeaders(t *testing.T) {
	h := headerTestHandler(false)
	tests := []struct {
		name    string
		headers map[string]string
		wantErr bool
	}{
		{"none", nil, false},
		{"authorization and custom allowed", map[string]string{"Authorization": "Bearer fake", "X-Custom": "1"}, false},
		{"webhook id", map[string]string{"X-Webhook-ID": "spoof"}, true},
		{"webhook id lower case", map[string]string{"x-webhook-id": "spoof"}, true},
		{"webhook prefix", map[string]string{"X-Webhook-Anything": "x"}, true},
		{"event type", map[string]string{"x-event-type": "block"}, true},
		{"content type", map[string]string{"CONTENT-TYPE": "text/plain"}, true},
		{"user agent", map[string]string{"User-Agent": "x"}, true},
		{"host", map[string]string{"Host": "evil.example"}, true},
		{"content length", map[string]string{"Content-Length": "1"}, true},
		{"transfer encoding", map[string]string{"Transfer-Encoding": "chunked"}, true},
		{"connection", map[string]string{"Connection": "close"}, true},
		{"signature header", map[string]string{"x-signature-256": "sha256=00"}, true},
		{"bad name", map[string]string{"Bad Name": "x"}, true},
		{"empty name", map[string]string{"": "x"}, true},
		{"crlf in value", map[string]string{"X-Custom": "a\r\nX-Evil: 1"}, true},
		{"lf in value", map[string]string{"X-Custom": "a\nb"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := h.Validate(&NotificationSetting{Type: NotificationTypeWebhook,
				Destination: Destination{WebhookURL: "http://example.com/hook", WebhookHeaders: tc.headers}})
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// recorder keeps the headers of the last request it received.
type recorder struct {
	mu  sync.Mutex
	hdr http.Header
	srv *httptest.Server
}

func newRecorder(t *testing.T, answer string) *recorder {
	r := &recorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.hdr = req.Header.Clone()
		r.mu.Unlock()
		_, _ = io.Copy(io.Discard, req.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recorder) headers() http.Header {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hdr
}

// spoofed holds user headers that try to replace every system header, as a
// setting stored before registration refused them would.
func spoofed() map[string]string {
	return map[string]string{
		"X-Webhook-ID": "spoof", "X-Event-Type": "spoof", "Content-Type": "text/plain",
		"User-Agent": "spoof", "X-Signature-256": "sha256=spoof", "Authorization": "Bearer fake-token", "X-Custom": "kept",
	}
}

func TestWebhookDeliverDoesNotOverrideSystemHeaders(t *testing.T) {
	rec := newRecorder(t, "")
	h := headerTestHandler(false)
	n := &Notification{ID: "notif-1", EventType: EventTypeBlock, CreatedAt: time.Now()}
	_, err := h.Deliver(context.Background(), n, &NotificationSetting{Type: NotificationTypeWebhook,
		Destination: Destination{WebhookURL: rec.srv.URL, WebhookSecret: "fake-secret", WebhookHeaders: spoofed()}})
	require.NoError(t, err)

	got := rec.headers()
	require.NotNil(t, got)
	assert.Equal(t, "notif-1", got.Get("X-Webhook-ID"))
	assert.Equal(t, string(EventTypeBlock), got.Get("X-Event-Type"))
	assert.Equal(t, "application/json", got.Get("Content-Type"))
	assert.Equal(t, "Indexer-Webhook/1.0", got.Get("User-Agent"))
	assert.NotEqual(t, "sha256=spoof", got.Get("X-Signature-256"))
	assert.Contains(t, got.Get("X-Signature-256"), "sha256=")
	assert.Equal(t, "Bearer fake-token", got.Get("Authorization"), "authorization is allowed")
	assert.Equal(t, "kept", got.Get("X-Custom"))
}

func TestWebhookVerifyDoesNotOverrideSystemHeaders(t *testing.T) {
	rec := newRecorder(t, "")
	h := headerTestHandler(true)
	// The answer does not matter: the request is what is checked.
	_ = h.VerifyDestination(context.Background(), &NotificationSetting{Type: NotificationTypeWebhook,
		Destination: Destination{WebhookURL: rec.srv.URL, WebhookSecret: "fake-secret", WebhookHeaders: spoofed()}})

	got := rec.headers()
	require.NotNil(t, got)
	assert.Equal(t, "url_verification", got.Get("X-Event-Type"))
	assert.Equal(t, "application/json", got.Get("Content-Type"))
	assert.Equal(t, "Indexer-Webhook/1.0", got.Get("User-Agent"))
	assert.NotEqual(t, "sha256=spoof", got.Get("X-Signature-256"))
	assert.Equal(t, "kept", got.Get("X-Custom"))
}
