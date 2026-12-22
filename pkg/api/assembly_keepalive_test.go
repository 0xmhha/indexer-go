package api

import (
	"context"
	"net"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	gws "github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// pipeListener accepts in-memory connections, so that a server runs on the
// fake clock of a synctest bubble.
type pipeListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newPipeListener() *pipeListener {
	return &pipeListener{conns: make(chan net.Conn), done: make(chan struct{})}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func (l *pipeListener) dial(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// TestAssemblyKeepAlive: EnableWebSocketKeepAlive reaches the subscription
// server of the root and of a chain, which then pings within a minute.
func TestAssemblyKeepAlive(t *testing.T) {
	for _, tc := range []struct{ multi, keepAlive bool }{{false, true}, {false, false}, {true, true}, {true, false}} {
		synctest.Test(t, func(t *testing.T) {
			bus := events.NewEventBus(16, 16)
			go bus.Run()
			defer bus.Stop()
			cfg := asmConfig(func(c *Config) { c.EnableWebSocketKeepAlive = tc.keepAlive })

			var s *Server
			var err error
			path := "/graphql/ws"
			if tc.multi {
				chains := newAsmChains(map[string]port.QueryStore{})
				chains.set("a", &asmStore{}, bus)
				s, err = NewServerWithOptions(cfg, zap.NewNop(), nil, &ServerOptions{Chains: chains})
				path = "/chains/a/graphql/ws"
			} else {
				s, err = NewServer(cfg, zap.NewNop(), &asmStore{})
			}
			require.NoError(t, err)
			defer func() { require.NoError(t, s.Stop(context.Background())) }()
			if !tc.multi {
				s.SetEventBus(bus)
			}

			listener := newPipeListener()
			web := &http.Server{Handler: s.Router()}
			served := make(chan struct{})
			go func() { defer close(served); _ = web.Serve(listener) }()
			defer func() { _ = web.Close(); <-served }()

			dialer := gws.Dialer{NetDialContext: listener.dial, Subprotocols: []string{"graphql-transport-ws"}}
			conn, _, err := dialer.Dial("ws://pipe"+path, nil)
			require.NoError(t, err)
			pinged := make(chan struct{}, 1)
			conn.SetPingHandler(func(string) error {
				select {
				case pinged <- struct{}{}:
				default:
				}
				return nil
			})
			read := make(chan struct{})
			go func() {
				defer close(read)
				for {
					if _, _, err := conn.ReadMessage(); err != nil {
						return
					}
				}
			}()
			defer func() { _ = conn.Close(); <-read }()

			got := false
			select {
			case <-pinged:
				got = true
			case <-time.After(time.Minute):
			}
			assert.Equal(t, tc.keepAlive, got, "multi %v", tc.multi)
		})
	}
}
