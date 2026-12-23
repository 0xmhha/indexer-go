package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// A limit the server cannot answer within is reported, not refused.
func TestExecutionTimeAboveTheWriteTimeoutIsReported(t *testing.T) {
	for limit, reported := range map[time.Duration]int{0: 0, 12 * time.Second: 0, 15 * time.Second: 1, time.Minute: 1} {
		core, logs := observer.New(zap.WarnLevel)
		cfg := DefaultConfig()
		cfg.GraphQLMaxExecutionTime = limit
		_, err := NewServer(cfg, zap.New(core), &mockStorage{})
		require.NoError(t, err, limit)
		assert.Len(t, logs.FilterMessage(msgExecutionTimeAboveWriteTimeout).All(), reported, limit)
	}
}

func TestNegativeExecutionTimeIsRefused(t *testing.T) {
	cfg := DefaultConfig()
	cfg.GraphQLMaxExecutionTime = -time.Second
	require.ErrorContains(t, cfg.Validate(), "execution time")
}
