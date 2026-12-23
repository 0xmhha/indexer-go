package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// testClock is a clock that moves when told.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// TestFeatureCacheKeepsItsAnswer: one read serves until it is
// featureAnswerTTL old; a failure is kept and logged the same way.
func TestFeatureCacheKeepsItsAnswer(t *testing.T) {
	core, logs := observer.New(zapcore.WarnLevel)
	clock := &testClock{now: time.Unix(1000, 0)}
	reads := 0
	var fail error
	c := &featureCache{now: clock.Now, timeout: time.Second, logger: zap.New(core),
		read: func(context.Context) ([]string, error) {
			reads++
			return []string{"address.index"}, fail
		}}
	ctx := context.Background()

	assert.Equal(t, []string{"address.index"}, c.Features(ctx))
	clock.Advance(featureAnswerTTL - time.Nanosecond)
	assert.Equal(t, []string{"address.index"}, c.Features(ctx))
	assert.Equal(t, 1, reads)

	fail = assert.AnError
	clock.Advance(time.Nanosecond)
	for range 3 {
		assert.Nil(t, c.Features(ctx))
	}
	assert.Equal(t, 2, reads)
	assert.Equal(t, 1, logs.FilterMessage(msgFeaturesUnknown).Len(), "once per read")

	fail = nil
	clock.Advance(featureAnswerTTL)
	assert.Equal(t, []string{"address.index"}, c.Features(ctx))
	assert.Equal(t, 3, reads)
}

// TestFeatureCacheReadsOnceAtATime: while a read is in progress no other
// starts. Before the first answer the requests share that read, afterwards
// they get the previous answer. A request that ends does not fail the read.
func TestFeatureCacheReadsOnceAtATime(t *testing.T) {
	clock := &testClock{now: time.Unix(1000, 0)}
	started, release := make(chan context.Context, 8), make(chan []string)
	c := &featureCache{now: clock.Now, timeout: time.Minute, logger: zap.NewNop(),
		read: func(ctx context.Context) ([]string, error) {
			started <- ctx
			select {
			case names := <-release:
				return names, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}}

	first, cancelFirst := context.WithCancel(context.Background())
	got := make(chan []string, 5)
	go func() { got <- c.Features(first) }()
	readCtx := <-started
	for range 4 {
		go func() { got <- c.Features(context.Background()) }()
	}
	gone, cancelGone := context.WithCancel(context.Background())
	cancelGone()
	assert.Nil(t, c.Features(gone), "a waiter leaves with its own request")

	cancelFirst()
	require.NoError(t, readCtx.Err(), "the read does not end with the request that started it")
	_, limited := readCtx.Deadline()
	assert.True(t, limited)
	release <- []string{"old"}
	for range 5 {
		assert.Equal(t, []string{"old"}, <-got)
	}

	clock.Advance(featureAnswerTTL)
	go func() { got <- c.Features(context.Background()) }()
	<-started
	assert.Equal(t, []string{"old"}, c.Features(context.Background()), "the previous answer during a read")
	release <- []string{"new"}
	assert.Equal(t, []string{"new"}, <-got)
	assert.Equal(t, []string{"new"}, c.Features(context.Background()))
	assert.Empty(t, started, "no further read")
}

// TestFeatureCacheEndsASlowRead: a read ends at its time limit and the answer
// is not known.
func TestFeatureCacheEndsASlowRead(t *testing.T) {
	c := &featureCache{now: time.Now, timeout: 10 * time.Millisecond, logger: zap.NewNop(),
		read: func(ctx context.Context) ([]string, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
	assert.Nil(t, c.Features(context.Background()))
}
