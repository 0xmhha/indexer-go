package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// TestSubscriptionStreamStopsWithTheServer: a stream connection counts
// for its key while open, and stopping the server closes it (going away)
// and leaves no goroutine behind.
func TestSubscriptionStreamStopsWithTheServer(t *testing.T) {
	baseline := goleak.IgnoreCurrent()
	streams := notifications.NewStreams(1)
	cfg := DefaultConfig()
	cfg.EnableGraphQL = true
	cfg.APIKeys = map[string]string{"alice-key-0123456789abcdef01": "alice"}
	s, err := NewServerWithOptions(cfg, zap.NewNop(), &mockStorage{}, &ServerOptions{NotificationStreams: streams})
	require.NoError(t, err)
	web := httptest.NewServer(s.Router())

	url := "ws" + strings.TrimPrefix(web.URL, "http") + SubscriptionStreamPath
	conn, _, err := gws.DefaultDialer.Dial(url, http.Header{"X-API-Key": {"alice-key-0123456789abcdef01"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return streams.Connected("alice") == 1 }, 5*time.Second, 5*time.Millisecond)

	require.NoError(t, s.Stop(context.Background()))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, _, err = conn.ReadMessage()
	require.True(t, gws.IsCloseError(err, gws.CloseGoingAway), "closed as going away: %v", err)
	require.Zero(t, streams.Connected("alice"))
	_ = conn.Close()
	web.Close()
	goleak.VerifyNone(t, baseline)
}

// TestSubscriptionStreamRefusedWhileStopping: a connection asked for once
// the server is stopping is refused (503) and holds no stream.
func TestSubscriptionStreamRefusedWhileStopping(t *testing.T) {
	baseline := goleak.IgnoreCurrent()
	streams := notifications.NewStreams(1)
	h := newSubscriptionStreams(streams, func(*http.Request) bool { return true }, zap.NewNop())
	h.close()
	web := httptest.NewServer(apiKeyLabel("alice", h))
	url := "ws" + strings.TrimPrefix(web.URL, "http")
	_, resp, err := gws.DefaultDialer.Dial(url, nil)
	require.Error(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.Zero(t, streams.Connected("alice"))
	web.Close()
	goleak.VerifyNone(t, baseline)
}

// TestSubscriptionStreamStopWaitsForHandlers: Stop waits for a handler
// that has begun but not yet registered its connection (the window a CI
// run hit: the stream was released after Stop returned), and that
// handler's stream is released by the time Stop returns.
func TestSubscriptionStreamStopWaitsForHandlers(t *testing.T) {
	streams := notifications.NewStreams(1)
	h := newSubscriptionStreams(streams, func(*http.Request) bool { return true }, zap.NewNop())
	require.True(t, h.begin(), "a handler has begun")
	st, err := streams.Open("alice")
	require.NoError(t, err)
	stopped := make(chan struct{})
	go func() { h.close(); close(stopped) }()
	select {
	case <-stopped:
		t.Fatal("close returned while a handler was still running")
	case <-time.After(50 * time.Millisecond):
	}
	// The handler ends: it releases its stream, then stops counting.
	streams.Close(st)
	h.wg.Done()
	<-stopped
	require.Zero(t, streams.Connected("alice"))
}

// apiKeyLabel serves h with requests carrying an API key of label.
func apiKeyLabel(label string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(apimiddleware.WithAPIKeyLabel(r.Context(), label)))
	})
}

// TestStreamClosesOnOversizedClientFrame: a client message over the read
// limit ends the connection (close code 1009) and releases the stream.
func TestStreamClosesOnOversizedClientFrame(t *testing.T) {
	baseline := goleak.IgnoreCurrent()
	streams := notifications.NewStreams(1)
	h := newSubscriptionStreams(streams, func(*http.Request) bool { return true }, zap.NewNop())
	web := httptest.NewServer(apiKeyLabel("alice", h))
	url := "ws" + strings.TrimPrefix(web.URL, "http")
	conn, _, err := gws.DefaultDialer.Dial(url, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return streams.Connected("alice") == 1 }, 5*time.Second, 5*time.Millisecond)

	// The server may close while the client is still writing, so the write
	// can fail with a broken pipe; the read then fails with a reset instead of
	// the 1009 close frame. Either way the connection ended, not timed out.
	_ = conn.WriteMessage(gws.TextMessage, []byte(strings.Repeat("a", 64<<10)))
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	_, _, err = conn.ReadMessage()
	require.Error(t, err)
	var netErr net.Error
	require.False(t, errors.As(err, &netErr) && netErr.Timeout(), "the server did not close the connection: %v", err)
	require.Eventually(t, func() bool { return streams.Connected("alice") == 0 }, 5*time.Second, 5*time.Millisecond,
		"the server released the stream")
	_ = conn.Close()
	web.Close()
	h.close()
	goleak.VerifyNone(t, baseline)
}

// TestStreamKeepsConnectionForPings: small client messages and ping/pong do not
// end a connection.
func TestStreamKeepsConnectionForPings(t *testing.T) {
	streams := notifications.NewStreams(1)
	h := newSubscriptionStreams(streams, func(*http.Request) bool { return true }, zap.NewNop())
	web := httptest.NewServer(apiKeyLabel("alice", h))
	defer web.Close()
	defer h.close()
	url := "ws" + strings.TrimPrefix(web.URL, "http")
	conn, _, err := gws.DefaultDialer.Dial(url, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.Eventually(t, func() bool { return streams.Connected("alice") == 1 }, 5*time.Second, 5*time.Millisecond)

	ponged := make(chan struct{}, 1)
	conn.SetPongHandler(func(string) error { ponged <- struct{}{}; return nil })
	go func() { // the client reads so its pong handler runs
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	require.NoError(t, conn.WriteMessage(gws.TextMessage, []byte(strings.Repeat("a", streamReadLimit))))
	require.NoError(t, conn.WriteControl(gws.PingMessage, []byte("hi"), time.Now().Add(time.Second)))
	select {
	case <-ponged:
	case <-time.After(5 * time.Second):
		t.Fatal("no pong")
	}
	require.Equal(t, 1, streams.Connected("alice"))
}

// TestStreamReaderPassesTheByteBound: a connection that reads is not ended
// however much it was sent in all.
func TestStreamReaderPassesTheByteBound(t *testing.T) {
	const sent, size = 12, 1 << 20 // twice that in hex: over the 16 MiB a connection may be behind
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	bus := events.NewEventBus(sent, sent)
	go bus.Run()
	defer bus.Stop()
	config := notifications.DefaultConfig()
	config.Enabled = true
	service := notifications.NewService(config, notifications.NewPebbleStorage(store), bus, zap.NewNop())
	require.NoError(t, service.Start(t.Context()))
	defer func() { require.NoError(t, service.Stop(context.Background())) }()
	_, err = notifications.ForCaller(service, "alice").CreateSetting(t.Context(), &notifications.NotificationSetting{
		Name: "logs", Type: notifications.NotificationTypeStream, Enabled: true,
		EventTypes: []notifications.EventType{notifications.EventTypeLog},
	})
	require.NoError(t, err)

	h := newSubscriptionStreams(service.Streams(), func(*http.Request) bool { return true }, zap.NewNop())
	web := httptest.NewServer(apiKeyLabel("alice", h))
	defer web.Close()
	defer h.close()
	conn, _, err := gws.DefaultDialer.Dial("ws"+strings.TrimPrefix(web.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.Eventually(t, func() bool { return service.Streams().Connected("alice") == 1 }, 5*time.Second, 5*time.Millisecond)
	total := 0
	for i := range sent {
		require.True(t, bus.Publish(events.NewLogEvent(&types.Log{Data: make([]byte, size), BlockNumber: uint64(i)})))
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(10*time.Second)))
		_, data, err := conn.ReadMessage()
		require.NoError(t, err, "message %d", i)
		total += len(data)
	}
	require.Greater(t, total, 16<<20)
}
