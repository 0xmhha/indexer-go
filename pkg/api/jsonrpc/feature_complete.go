package jsonrpc

// A method that reads what an optional feature writes answers only when the
// feature covers every indexed block: a partial answer would pass for the
// whole history.

import (
	"context"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// indexIncompleteMessage is the message of IndexIncomplete; its data names
// the feature.
const indexIncompleteMessage = "index is not complete"

// incompleteIndex is the refusal of IndexIncomplete: it states its own data,
// the feature's name, which the server chose.
type incompleteIndex struct{ feature string }

// Extensions is the data of the answer.
func (i incompleteIndex) Extensions() map[string]interface{} {
	return map[string]interface{}{"feature": i.feature}
}

// IndexIncompleteError is the answer of a method whose feature is off or has
// not processed every indexed block.
func IndexIncompleteError(feature string) *Error {
	const message = indexIncompleteMessage
	refusal := incompleteIndex{feature: feature}
	return NewError(IndexIncomplete, message, refusal.Extensions())
}

// RequireFeature returns nil when the named feature is on and has processed
// every indexed block, IndexIncompleteError when it is not or the store
// records no feature states, and an internal error when they cannot be read.
func RequireFeature(ctx context.Context, d MethodDeps, feature string) *Error {
	complete, rpcErr := featureComplete(ctx, d.Storage, d.Logger, feature)
	if rpcErr != nil || complete {
		return rpcErr
	}
	return IndexIncompleteError(feature)
}

// featureComplete reports whether the data of a feature covers every indexed
// block: active without a gap, the check GraphQL makes before it reads an
// index.
func featureComplete(ctx context.Context, store port.QueryStore, logger *zap.Logger, feature string) (bool, *Error) {
	states, ok := store.(interface {
		FeatureStates(ctx context.Context) (map[string]port.FeatureState, error)
	})
	if !ok {
		return false, nil
	}
	all, err := states.FeatureStates(ctx)
	if err != nil {
		return false, InternalFailure(ctx, logger, "failed to read the feature states", err)
	}
	return all[feature].Complete(), nil
}
