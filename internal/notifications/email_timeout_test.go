package notifications

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// silentServer accepts connections and never answers. Close releases the
// held connections and waits for the accept loop.
type silentServer struct {
	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
	done  chan struct{}
}

func newSilentServer(t *testing.T) *silentServer {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s := &silentServer{ln: ln, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
		}
	}()
	t.Cleanup(s.close)
	return s
}

func (s *silentServer) close() {
	_ = s.ln.Close()
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
}

func TestSendMailTimesOutOnSilentServer(t *testing.T) {
	for _, useTLS := range []bool{true, false} {
		name := "plain"
		if useTLS {
			name = "tls"
		}
		t.Run(name, func(t *testing.T) {
			srv := newSilentServer(t)
			host, port, err := net.SplitHostPort(srv.ln.Addr().String())
			require.NoError(t, err)
			var portNum int
			for _, c := range port {
				portNum = portNum*10 + int(c-'0')
			}
			h := injectionTestHandler(EmailConfig{SMTPHost: host, SMTPPort: portNum, UseTLS: useTLS})

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			done := make(chan error, 1) // buffered: the sender never blocks on a gone test
			go func() { done <- h.sendMail(ctx, []string{"u@example.com"}, nil, []byte("x")) }()

			select {
			case err := <-done:
				assert.Error(t, err)
			case <-time.After(5 * time.Second):
				// Release the stuck connection so the goroutine can end.
				srv.close()
				<-done
				t.Fatal("sendMail did not return within its context deadline")
			}
		})
	}
}
