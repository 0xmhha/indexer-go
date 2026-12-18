package multichain

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// TestFactoryFailureWithCallerCancelIsLogged: the caller's context ends while
// the factory runs and the factory then fails. The chain is Stopped and the
// start returns ErrChainStopped, but the factory's own error is not lost.
func TestFactoryFailureWithCallerCancelIsLogged(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	factory := func(context.Context, *ChainConfig) (Indexer, error) {
		close(entered)
		<-release
		return nil, errRacingFailure
	}
	core, logs := observer.New(zapcore.DebugLevel)
	ci := NewChainInstance(testChainConfig("factory-cancel"), factory, zap.New(core))
	var policyCalls atomic.Int32
	ci.onFailure = func(string, error) bool { policyCalls.Add(1); return false }

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	startErr := make(chan error, 1)
	go func() { startErr <- ci.Start(ctx) }()
	<-entered
	cancel()
	close(release)

	require.ErrorIs(t, <-startErr, ErrChainStopped)
	require.Equal(t, StatusStopped, ci.Status())
	requireNoFailureRecorded(t, ci, &policyCalls)

	var logged bool
	for _, e := range logs.All() {
		for _, f := range e.Context {
			if err, ok := f.Interface.(error); ok && errors.Is(err, errRacingFailure) {
				logged = true
			}
		}
	}
	require.True(t, logged, "the factory error of a cancelled start was not logged")
}
