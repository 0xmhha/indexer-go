package api

import (
	"context"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// heldReads is a store whose outbox reads wait for release and are counted.
type heldReads struct {
	mockStorage
	port.Outbox // the rest of the port, never called
	release     chan struct{}

	mu            sync.Mutex
	running, peak int
}

func (h *heldReads) ReadOutbox(ctx context.Context, _ uint64, _ int) ([]port.OutboxEntry, error) {
	h.mu.Lock()
	h.running++
	h.peak = max(h.peak, h.running)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.running--
		h.mu.Unlock()
	}()
	select {
	case <-h.release:
	case <-ctx.Done():
	}
	return nil, ctx.Err()
}

func (h *heldReads) LastOutboxSeq(context.Context) (uint64, error) { return 0, nil }

func (h *heldReads) peakReads() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.peak
}

// TestSubscriptionCatchUpSettingsReachBothModes: the connections of one
// client, the init timeout and the outbox reads of resuming subscriptions are
// those configured, on the root's and on every chain's subscription server.
func TestSubscriptionCatchUpSettingsReachBothModes(t *testing.T) {
	bus := events.NewEventBus(16, 16)
	go bus.Run()
	t.Cleanup(bus.Stop)

	for name, tt := range map[string]struct {
		path       string
		multichain bool
	}{
		"single chain": {"/graphql/ws", false},
		"multichain":   {"/chains/b/graphql/ws", true},
	} {
		start := func(t *testing.T, set func(*Config)) (*httptest.Server, *heldReads) {
			t.Helper()
			cfg := DefaultConfig()
			cfg.StreamResume = true
			set(cfg)
			held := &heldReads{release: make(chan struct{})}
			var store port.QueryStore = held
			var opts *ServerOptions
			if tt.multichain {
				opts = &ServerOptions{Chains: twoChains{oneChain{store: held, bus: bus}}}
				store = nil
			}
			s, err := NewServerWithOptions(cfg, zap.NewNop(), store, opts)
			require.NoError(t, err)
			s.SetEventBus(bus)
			srv := httptest.NewServer(s.Router())
			t.Cleanup(srv.Close)
			t.Cleanup(func() { _ = s.Stop(context.Background()) })
			t.Cleanup(func() { close(held.release) })
			return srv, held
		}
		t.Run(name+"/connections per client", func(t *testing.T) {
			srv, _ := start(t, func(c *Config) { c.MaxSubscriptionConnectionsPerClient = 1 })
			require.NoError(t, initSubscription(t, dialSubscription(t, srv, tt.path)))
			requireTooMany(t, srv, tt.path)
		})
		t.Run(name+"/init timeout", func(t *testing.T) {
			srv, _ := start(t, func(c *Config) { c.SubscriptionInitTimeout = 50 * time.Millisecond })
			conn := dialSubscription(t, srv, tt.path)
			require.NoError(t, conn.SetReadDeadline(time.Now().Add(subscriptionStopWithin)))
			_, _, err := conn.ReadMessage()
			require.True(t, websocket.IsCloseError(err, 4408), "%v", err)
		})
		t.Run(name+"/catch-up reads", func(t *testing.T) {
			srv, held := start(t, func(c *Config) { c.SubscriptionMaxCatchUpReads = 1 })
			conn := dialSubscription(t, srv, tt.path)
			require.NoError(t, initSubscription(t, conn))
			// Positions far apart, so the reads are not shared.
			for id, from := range map[string]int{"a": 1, "b": 10_000} {
				require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe",
					"payload": map[string]any{"query": `subscription { newBlock { number } }`,
						"variables": map[string]any{"fromSequence": from}}}))
			}
			require.Eventually(t, func() bool { return held.peakReads() > 0 }, subscriptionStopWithin, time.Millisecond)
			time.Sleep(100 * time.Millisecond)
			require.Equal(t, 1, held.peakReads())
		})
	}
}
