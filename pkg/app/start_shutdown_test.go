package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const (
	// runUntilDoneNever is how long a test waits to prove a call stays
	// absent; the wait is bounded and only the negative case needs it.
	runUntilDoneNever = 100 * time.Millisecond
	// runUntilDoneWithin bounds waits for calls that must happen.
	runUntilDoneWithin = 5 * time.Second
	runUntilDoneTick   = time.Millisecond
)

// TestRunUntilDoneJoinsRunBeforeShutdown: after ctx ends, shutdown waits
// until run has returned.
func TestRunUntilDoneJoinsRunBeforeShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	release := make(chan struct{})
	var runReturned, shutdownCalled atomic.Bool
	var shutdownSawRunReturned atomic.Bool

	run := func(context.Context) error {
		<-release // ignores ctx: models in-flight indexing
		runReturned.Store(true)
		return nil
	}
	shutdown := func() {
		shutdownSawRunReturned.Store(runReturned.Load())
		shutdownCalled.Store(true)
	}
	done := make(chan error, 1)
	go func() { done <- runUntilDone(ctx, run, shutdown, zap.NewNop(), time.Minute) }()

	cancel()
	require.Never(t, shutdownCalled.Load, runUntilDoneNever, runUntilDoneTick)
	close(release)
	require.NoError(t, <-done)
	require.True(t, shutdownCalled.Load())
	require.True(t, shutdownSawRunReturned.Load(), "shutdown ran before run returned")
}

// TestRunUntilDoneGivesUpAfterGrace: a run that does not return does not
// block shutdown for ever.
func TestRunUntilDoneGivesUpAfterGrace(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	var shutdowns atomic.Int32

	done := make(chan error, 1)
	go func() {
		done <- runUntilDone(ctx,
			func(context.Context) error { <-stuck; return nil },
			func() { shutdowns.Add(1) }, zap.NewNop(), 50*time.Millisecond)
	}()
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(runUntilDoneWithin):
		t.Fatal("runUntilDone did not give up after the grace period")
	}
	require.EqualValues(t, 1, shutdowns.Load())
}

// TestRunUntilDoneReturnsRunError: the run error is returned and shutdown
// still runs once.
func TestRunUntilDoneReturnsRunError(t *testing.T) {
	boom := errors.New("boom")
	var shutdowns atomic.Int32
	err := runUntilDone(t.Context(),
		func(context.Context) error { return boom },
		func() { shutdowns.Add(1) }, zap.NewNop(), time.Minute)
	require.ErrorIs(t, err, boom)
	require.EqualValues(t, 1, shutdowns.Load())
}

// TestRunUntilDoneTreatsCanceledAsNormalStop: a context.Canceled return is
// not an error.
func TestRunUntilDoneTreatsCanceledAsNormalStop(t *testing.T) {
	var shutdowns atomic.Int32
	err := runUntilDone(t.Context(),
		func(context.Context) error { return context.Canceled },
		func() { shutdowns.Add(1) }, zap.NewNop(), time.Minute)
	require.NoError(t, err)
	require.EqualValues(t, 1, shutdowns.Load())
}
