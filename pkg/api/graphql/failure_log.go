package graphql

import (
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
)

// resolverFailure is a failure the handler logs, with what its resolver knows
// about it. It reads and unwraps as the failure itself.
type resolverFailure struct {
	err     error
	message string
	fields  []zap.Field
}

// Error returns the failure's own text.
func (f *resolverFailure) Error() string { return f.err.Error() }

// Unwrap returns the failure.
func (f *resolverFailure) Unwrap() error { return f.err }

// resolveFailure returns the error a resolver answers for err, which is logged
// once. The handler logs the failures a client does not read, so those are
// only given the message and fields its entry adds; the others are logged
// here. The caller returns the result, wrapped with %w or as it is.
func (s *Schema) resolveFailure(message string, err error, fields ...zap.Field) error {
	if publicerror.Allowed(err) {
		s.logger.Error(message, append(fields, zap.Error(rpcproxy.LogError(err)))...)
		return err
	}
	return &resolverFailure{err: err, message: message, fields: fields}
}
