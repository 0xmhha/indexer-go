package jsonrpc

// Calls of statistic methods (Spec.Statistic) pass the chain's gate, which
// bounds how many statistic queries run at once over every API.

import (
	"context"
	"errors"

	"go.uber.org/zap"

	apimiddleware "github.com/0xmhha/indexer-go/internal/api/middleware"
)

// msgCallRefused is the log line of a call refused because every statistic
// slot stayed taken.
const msgCallRefused = "JSON-RPC statistic call refused: too many are running"

// refused is the answer of a statistic call that got no slot; err is from
// apimiddleware.StatisticGate.Acquire.
func (h *Handler) refused(ctx context.Context, method string, t requestTime, err error) *Error {
	var busy *apimiddleware.StatisticsBusyError
	switch {
	case endedByTimeLimit(ctx):
		return h.timedOut(method, t)
	case errors.As(err, &busy):
		h.logger.Debug(msgCallRefused, zap.String("method", clip(method)))
		return NewError(ServerBusy, "too many statistic queries are running; retry later", busy.Extensions())
	default: // the request's own end: the client left
		return InternalFailure(ctx, h.logger, "the request ended before the call ran", err)
	}
}
