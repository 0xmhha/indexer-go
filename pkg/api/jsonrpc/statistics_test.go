package jsonrpc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
)

const statWait = 20 * time.Millisecond

// statCall is a call of the statistic method statServer adds.
const statCall = `{"jsonrpc":"2.0","id":1,"method":"test_statistic"}`

// statProbe counts the statistic reads and tells whether the slot was taken.
type statProbe struct {
	*mockStorage
	gate  *apimiddleware.StatisticGate
	reads int
	held  int
}

func (s *statProbe) statistic(_ *Handler, ctx context.Context, _ json.RawMessage) (interface{}, *Error) {
	s.reads++
	ended, cancel := context.WithCancel(ctx)
	cancel()
	if release, err := s.gate.Acquire(ended); err != nil {
		s.held++
	} else {
		release()
	}
	return 0, nil
}

func statServer(t *testing.T, slots int) (*Server, *statProbe) {
	t.Helper()
	probe := &statProbe{mockStorage: &mockStorage{latestHeight: 3}, gate: apimiddleware.NewStatisticGate(slots, statWait)}
	srv := NewServer(probe, zap.NewNop())
	t.Cleanup(srv.Close)
	srv.SetStatisticGate(probe.gate)
	srv.handler.registry["test_statistic"] = &Spec{Name: "test_statistic", Access: AccessRead, Statistic: true, builtin: probe.statistic}
	return srv, probe
}

func postCall(t *testing.T, srv *Server, ctx context.Context, body string) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/rpc", strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w.Body.String()
}

func TestAStatisticCallWaitsForASlot(t *testing.T) {
	srv, probe := statServer(t, 1)
	release, err := probe.gate.Acquire(context.Background())
	require.NoError(t, err)

	var answer struct{ Error *Error }
	require.NoError(t, json.Unmarshal([]byte(postCall(t, srv, context.Background(), statCall)), &answer))
	require.NotNil(t, answer.Error, "the call is refused")
	assert.Equal(t, ServerBusy, answer.Error.Code)
	assert.Equal(t, map[string]interface{}{"code": "RETRY_LATER", "retryAfterMs": float64(2000)}, answer.Error.Data)
	assert.Zero(t, probe.reads)

	other := postCall(t, srv, context.Background(), `{"jsonrpc":"2.0","id":1,"method":"getLatestHeight"}`)
	assert.NotContains(t, other, "error")

	release()
	assert.NotContains(t, postCall(t, srv, context.Background(), statCall), "error")
	assert.Equal(t, 1, probe.held, "the slot is held while the call executes")
}

func TestABatchTakesASlotPerStatisticCall(t *testing.T) {
	srv, probe := statServer(t, 1)
	free := false
	srv.handler.registry["test_plain"] = &Spec{Name: "test_plain", Access: AccessRead,
		builtin: func(_ *Handler, ctx context.Context, _ json.RawMessage) (interface{}, *Error) {
			release, err := probe.gate.Acquire(ctx)
			if free = err == nil; free {
				release()
			}
			return 0, nil
		}}
	plain := `{"jsonrpc":"2.0","id":2,"method":"test_plain"}`
	body := postCall(t, srv, context.Background(), "["+statCall+","+plain+","+statCall+"]")
	assert.NotContains(t, body, "error")
	assert.True(t, free, "a call that is no statistic runs without the slot")
	assert.Equal(t, 2, probe.reads)
	assert.Equal(t, 2, probe.held)
}

func TestTheTimeLimitDuringTheWaitOfACallAnswersAsTheTimeLimit(t *testing.T) {
	srv, probe := statServer(t, 1)
	srv.SetMaxExecutionTime(time.Millisecond)
	release, err := probe.gate.Acquire(context.Background())
	require.NoError(t, err)
	defer release()
	assert.Contains(t, postCall(t, srv, context.Background(), statCall), `"code":-32061`)
	assert.Zero(t, probe.reads)
}

func TestAClientThatLeavesWhileItsCallWaits(t *testing.T) {
	srv, probe := statServer(t, 1)
	release, err := probe.gate.Acquire(context.Background())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body := postCall(t, srv, ctx, statCall)
	assert.NotContains(t, body, "-32062")
	assert.Zero(t, probe.reads, "nothing executes without a slot")
	release()
}
