package jsonrpc

// The execution time limit (api.jsonrpc.max_execution_time): one time for the
// calls of an HTTP request.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"
)

// errExecutionTimeLimit is the cancel cause of a call whose request reached
// its time. It tells that end from the request's own.
var errExecutionTimeLimit = errors.New("execution time limit reached")

// msgCallTimedOut is the log line of a call ended by the execution time limit.
const msgCallTimedOut = "JSON-RPC call exceeded the execution time limit"

// requestTime is the execution time of one request, which the calls of a
// batch share. The zero value is no limit.
type requestTime struct {
	limit time.Duration
	end   time.Time
}

// startRequestTime starts the time of a request whose body has been read.
func (h *Handler) startRequestTime() requestTime {
	if h.maxTime <= 0 {
		return requestTime{}
	}
	return requestTime{limit: h.maxTime, end: time.Now().Add(h.maxTime)}
}

// over reports whether no further call of the request is to be started.
func (t requestTime) over() bool { return !t.end.IsZero() && !time.Now().Before(t.end) }

// bound returns the context a reading call runs on.
func (t requestTime) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if t.end.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadlineCause(ctx, t.end, errExecutionTimeLimit)
}

// endedByTimeLimit reports whether ctx ended because the request's time did,
// and not because the client left.
func endedByTimeLimit(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), errExecutionTimeLimit)
}

// timedOut is the answer of a call the execution time limit ended or kept from
// starting. It logs the call once, without its params.
func (h *Handler) timedOut(method string, t requestTime) *Error {
	h.logger.Warn(msgCallTimedOut, zap.String("method", clip(method)), zap.Duration("limit", t.limit))
	msg := fmt.Sprintf("request exceeded the execution time limit of %s", t.limit)
	return NewError(RequestTimeout, msg, nil)
}
