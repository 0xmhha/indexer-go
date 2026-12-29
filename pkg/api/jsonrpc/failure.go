package jsonrpc

import (
	"context"
	"errors"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// methodKey is the context key of the name of the method being served.
type methodKey struct{}

// InternalFailure returns the error a method answers when the server failed:
// code InternalError with message, and as data what a client may read of err,
// which is a fixed text for a failure of the store or of another part of the
// server. It logs err, with the method's name and fields, so a method does
// not log it as well. A method registered from outside this package answers
// its failures through it.
func InternalFailure(ctx context.Context, logger *zap.Logger, message string, err error, fields ...zap.Field) *Error {
	return failure(ctx, logger, InternalError, message, err, fields...)
}

// inputError is a refusal of what the caller sent, found where the server's
// own failures are also found. The caller reads its text.
type inputError struct{ error }

// failure is InternalFailure for any code. It logs a failure as an error, and
// what is expected for debugging only: what the client may read of err does not
// matter there.
func failure(ctx context.Context, logger *zap.Logger, code int, message string, err error, fields ...zap.Field) *Error {
	return answerFailure(ctx, logger, expected(err), code, message, err, fields...)
}

// notificationFailure is InternalFailure for the notification methods, whose
// service refuses what a key may not do or gave wrongly with texts of its own.
// Such a refusal is no failure of the server.
func notificationFailure(ctx context.Context, logger *zap.Logger, message string, err error) *Error {
	refused := publicerror.Allowed(err) && !errors.Is(err, context.DeadlineExceeded)
	return answerFailure(ctx, logger, refused, InternalError, message, err)
}

// expected reports whether err is no failure of the server: the caller left
// or sent something unusable, or the data is in a state a client meets in
// normal operation.
func expected(err error) bool {
	var input inputError
	if errors.As(err, &input) {
		return true
	}
	for _, state := range []error{context.Canceled, port.ErrNotFound,
		port.ErrExecutionRewinding, port.ErrExecutionStale, port.ErrExecutionCoverage} {
		if errors.Is(err, state) {
			return true
		}
	}
	return false
}

// logFailure logs a failure answered with a text of its own.
func logFailure(ctx context.Context, logger *zap.Logger, message string, err error) {
	logCause(ctx, logger, expected(err), message, err)
}

func answerFailure(ctx context.Context, logger *zap.Logger, debug bool, code int, message string, err error, fields ...zap.Field) *Error {
	logCause(ctx, logger, debug, message, err, fields...)
	return NewError(code, message, publicerror.Text(err))
}

func logCause(ctx context.Context, logger *zap.Logger, debug bool, message string, err error, fields ...zap.Field) {
	log := logger.Error
	// The dispatcher warns of a call the time limit ended.
	if debug || endedByTimeLimit(ctx) && errors.Is(err, context.DeadlineExceeded) {
		log = logger.Debug
	}
	method, _ := ctx.Value(methodKey{}).(string)
	log(message, append(fields, zap.String("method", method), zap.Error(publicerror.Log(err)))...)
}
