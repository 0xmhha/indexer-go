package jsonrpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func TestRequireFeature(t *testing.T) {
	const feature = "token.transfers"
	st, _, _ := idxStore(t)
	for name, tc := range map[string]struct {
		states   map[string]port.FeatureState
		complete bool
	}{
		"never on": {states: map[string]port.FeatureState{}},
		"off":      {states: map[string]port.FeatureState{feature: {Through: 33}}},
		"gap":      {states: map[string]port.FeatureState{feature: {Active: true, Gap: &port.BlockRange{To: 2}}}},
		"complete": {states: map[string]port.FeatureState{feature: {Active: true}}, complete: true},
	} {
		t.Run(name, func(t *testing.T) {
			view := idxView(st)
			view.states = tc.states
			rpcErr := RequireFeature(context.Background(), MethodDeps{Storage: view, Logger: zap.NewNop()}, feature)
			if tc.complete {
				assert.Nil(t, rpcErr)
				return
			}
			require.NotNil(t, rpcErr)
			assert.Equal(t, IndexIncomplete, rpcErr.Code)
			assert.Equal(t, "index is not complete", rpcErr.Message)
			assert.Equal(t, map[string]interface{}{"feature": feature}, rpcErr.Data)
		})
	}

	view := idxView(st)
	view.stateErr = storeFailure()
	rpcErr := RequireFeature(context.Background(), MethodDeps{Storage: view, Logger: zap.NewNop()}, feature)
	require.NotNil(t, rpcErr)
	assert.Equal(t, InternalError, rpcErr.Code)
	assert.NotContains(t, rpcErr.Error(), privateCause)

	// A store that records no feature states covers nothing.
	rpcErr = RequireFeature(context.Background(), MethodDeps{Storage: &faultyStore{}, Logger: zap.NewNop()}, feature)
	require.NotNil(t, rpcErr)
	assert.Equal(t, IndexIncomplete, rpcErr.Code)
}
