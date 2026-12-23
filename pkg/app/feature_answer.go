package app

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"
)

const (
	// featureAnswerTTL is how long an API process answers /version with what
	// its last read of the feature states found, a failure included.
	featureAnswerTTL = 5 * time.Second
	// featureReadTimeout bounds one such read.
	featureReadTimeout = 2 * time.Second

	// msgFeaturesUnknown is logged when the feature states cannot be read.
	msgFeaturesUnknown = "version: active features are unknown"
)

// featureCache keeps the answer of an API process's read of the feature
// states, so that requests for it cost at most one read at a time and one
// each featureAnswerTTL.
type featureCache struct {
	read    func(context.Context) ([]string, error)
	now     func() time.Time
	timeout time.Duration
	logger  *zap.Logger

	mu      sync.Mutex
	names   []string      // of the last read; nil when not known
	until   time.Time     // when names expire; zero before the first read ends
	reading chan struct{} // closed when the read in progress ends; nil without one
}

// Features returns the features of the last read, reading when that is older
// than featureAnswerTTL. While one request reads, the others get the previous
// answer; before there is one they wait for the read, as long as ctx lasts.
func (c *featureCache) Features(ctx context.Context) []string {
	c.mu.Lock()
	if c.reading == nil && !c.now().Before(c.until) {
		done := make(chan struct{})
		c.reading = done
		c.mu.Unlock()
		return c.refresh(ctx, done)
	}
	names, known, reading := c.names, !c.until.IsZero(), c.reading
	c.mu.Unlock()
	if known {
		return names
	}
	select {
	case <-reading:
	case <-ctx.Done():
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.names
}

// refresh reads and keeps the answer. The read ends with its own time limit,
// not with ctx: others wait for it, whatever becomes of this request.
func (c *featureCache) refresh(ctx context.Context, done chan struct{}) (names []string) {
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	defer cancel()
	defer func() { // also after a panic, so that no request waits forever
		c.mu.Lock()
		defer c.mu.Unlock()
		c.names, c.until, c.reading = names, c.now().Add(featureAnswerTTL), nil
		close(done)
	}()
	names, err := c.read(readCtx)
	if err != nil {
		c.logger.Warn(msgFeaturesUnknown, zap.Error(err))
		return nil
	}
	return names
}
