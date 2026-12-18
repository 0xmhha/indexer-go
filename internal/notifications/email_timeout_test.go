package notifications

import (
	"context"
	"errors"
	"net"
	"strconv"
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
	const limit = 100 * time.Millisecond
	// How the limit reaches sendMail: the handler's own timeouts with a
	// context that has no deadline, or the context's deadline alone.
	limits := map[string]func(h *EmailHandler) (context.Context, context.CancelFunc){
		"handler timeouts": func(h *EmailHandler) (context.Context, context.CancelFunc) {
			h.dialTimeout, h.sessionTimeout = limit, limit
			return context.WithCancel(context.Background())
		},
		"context deadline": func(*EmailHandler) (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), limit)
		},
	}
	for limitName, withLimit := range limits {
		for _, useTLS := range []bool{true, false} {
			name := limitName + "/plain"
			if useTLS {
				name = limitName + "/tls"
			}
			t.Run(name, func(t *testing.T) {
				srv := newSilentServer(t)
				host, port, err := net.SplitHostPort(srv.ln.Addr().String())
				require.NoError(t, err)
				portNum, err := strconv.Atoi(port)
				require.NoError(t, err)
				h := injectionTestHandler(EmailConfig{SMTPHost: host, SMTPPort: portNum, UseTLS: useTLS})
				ctx, cancel := withLimit(h)
				defer cancel()

				start := time.Now()
				done := make(chan error, 1) // buffered: the sender never blocks on a gone test
				go func() { done <- h.sendMail(ctx, []string{"u@example.com"}, nil, []byte("x")) }()

				select {
				case err := <-done:
					require.Error(t, err)
					var netErr net.Error
					timedOut := errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
					assert.True(t, timedOut, "a timeout, got: %v", err)
					assert.Less(t, time.Since(start), 2*time.Second)
				case <-time.After(3 * time.Second):
					// Release the stuck connection so the goroutine can end.
					srv.close()
					<-done
					t.Fatal("sendMail did not return within its limit")
				}
			})
		}
	}
}
