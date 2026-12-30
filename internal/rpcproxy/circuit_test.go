package rpcproxy

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// ========== CircuitBreaker ==========

func TestCircuitBreaker_InitialState(t *testing.T) {
	cb := NewCircuitBreaker(nil)

	assert.Equal(t, CircuitClosed, cb.State())
	assert.True(t, cb.Allow())
}

func TestCircuitBreaker_OpensAfterMaxFailures(t *testing.T) {
	cfg := &CircuitBreakerConfig{
		MaxFailures:      3,
		ResetTimeout:     time.Second,
		HalfOpenRequests: 2,
	}
	cb := NewCircuitBreaker(cfg)

	cb.RecordFailure()
	cb.RecordFailure()
	assert.Equal(t, CircuitClosed, cb.State())
	assert.True(t, cb.Allow())

	cb.RecordFailure() // 3rd failure — opens
	assert.Equal(t, CircuitOpen, cb.State())
	assert.False(t, cb.Allow())
}

func TestCircuitBreaker_HalfOpenAfterTimeout(t *testing.T) {
	cfg := &CircuitBreakerConfig{
		MaxFailures:      1,
		ResetTimeout:     50 * time.Millisecond,
		HalfOpenRequests: 2,
	}
	cb := NewCircuitBreaker(cfg)

	cb.RecordFailure() // Opens
	assert.Equal(t, CircuitOpen, cb.State())

	time.Sleep(80 * time.Millisecond)

	// Allow() should transition to half-open
	assert.True(t, cb.Allow())
	assert.Equal(t, CircuitHalfOpen, cb.State())
}

func TestCircuitBreaker_ClosesAfterHalfOpenSuccess(t *testing.T) {
	cfg := &CircuitBreakerConfig{
		MaxFailures:      1,
		ResetTimeout:     50 * time.Millisecond,
		HalfOpenRequests: 2,
	}
	cb := NewCircuitBreaker(cfg)

	cb.RecordFailure() // Open
	time.Sleep(80 * time.Millisecond)
	cb.Allow() // Transition to half-open

	cb.RecordSuccess()
	assert.Equal(t, CircuitHalfOpen, cb.State()) // Still half-open (need 2)

	cb.RecordSuccess()
	assert.Equal(t, CircuitClosed, cb.State()) // Closed after 2 successes
}

func TestCircuitBreaker_HalfOpenFailureReopens(t *testing.T) {
	cfg := &CircuitBreakerConfig{
		MaxFailures:      1,
		ResetTimeout:     50 * time.Millisecond,
		HalfOpenRequests: 3,
	}
	cb := NewCircuitBreaker(cfg)

	cb.RecordFailure() // Open
	time.Sleep(80 * time.Millisecond)
	cb.Allow() // Half-open

	cb.RecordFailure() // Any failure in half-open reopens
	assert.Equal(t, CircuitOpen, cb.State())
}

func TestCircuitBreaker_HalfOpenLimitsRequests(t *testing.T) {
	cfg := &CircuitBreakerConfig{
		MaxFailures:      1,
		ResetTimeout:     50 * time.Millisecond,
		HalfOpenRequests: 2,
	}
	cb := NewCircuitBreaker(cfg)

	cb.RecordFailure() // Open
	time.Sleep(80 * time.Millisecond)
	cb.Allow() // Half-open, successes=0

	assert.True(t, cb.Allow()) // successes=0 < 2
	cb.RecordSuccess()         // successes=1
	assert.True(t, cb.Allow()) // successes=1 < 2
	cb.RecordSuccess()         // successes=2 → closed
	assert.Equal(t, CircuitClosed, cb.State())
}

func TestCircuitBreaker_Reset(t *testing.T) {
	cfg := &CircuitBreakerConfig{
		MaxFailures:      1,
		ResetTimeout:     time.Hour,
		HalfOpenRequests: 1,
	}
	cb := NewCircuitBreaker(cfg)

	cb.RecordFailure() // Open
	assert.Equal(t, CircuitOpen, cb.State())

	cb.Reset()
	assert.Equal(t, CircuitClosed, cb.State())
	assert.True(t, cb.Allow())
}

func TestCircuitBreaker_SuccessResetsFailureCount(t *testing.T) {
	cfg := &CircuitBreakerConfig{
		MaxFailures:      3,
		ResetTimeout:     time.Second,
		HalfOpenRequests: 1,
	}
	cb := NewCircuitBreaker(cfg)

	cb.RecordFailure()
	cb.RecordFailure()
	cb.RecordSuccess() // Resets failure count to 0
	cb.RecordFailure()
	cb.RecordFailure()

	// Still closed — success reset the counter
	assert.Equal(t, CircuitClosed, cb.State())
}

// ========== CircuitState ==========

func TestCircuitState_String(t *testing.T) {
	assert.Equal(t, "closed", CircuitClosed.String())
	assert.Equal(t, "open", CircuitOpen.String())
	assert.Equal(t, "half-open", CircuitHalfOpen.String())
	assert.Equal(t, "unknown", CircuitState(99).String())
}

// ========== ProxyError ==========

func TestProxyError(t *testing.T) {
	err := &ProxyError{Code: "TEST", Message: "test error"}
	assert.Equal(t, "TEST: test error", err.Error())
}

func TestProxyErrors_Predefined(t *testing.T) {
	assert.Contains(t, ErrCircuitOpen.Error(), "CIRCUIT_OPEN")
	assert.Contains(t, ErrRateLimited.Error(), "RATE_LIMITED")
	assert.Contains(t, ErrContractNotVerified.Error(), "CONTRACT_NOT_VERIFIED")
	assert.Contains(t, ErrABINotFound.Error(), "ABI_NOT_FOUND")
	assert.Contains(t, ErrMethodNotFound.Error(), "METHOD_NOT_FOUND")
}

// ========== Config Defaults ==========

func TestDefaultConfigs(t *testing.T) {
	cc := DefaultCacheConfig()
	assert.Equal(t, 10000, cc.MaxSize)
	assert.Equal(t, 30*time.Second, cc.DefaultTTL)

	rc := DefaultRateLimitConfig()
	assert.Equal(t, float64(100), rc.RequestsPerSecond)
	assert.True(t, rc.PerIPLimit)

	cbc := DefaultCircuitBreakerConfig()
	assert.Equal(t, 5, cbc.MaxFailures)
	assert.Equal(t, 30*time.Second, cbc.ResetTimeout)

	cfg := DefaultConfig()
	require.NotNil(t, cfg.Cache)
	require.NotNil(t, cfg.RateLimit)
	require.NotNil(t, cfg.CircuitBreaker)
}

// ========== Proxy (Metrics, RateLimiter) ==========

func TestProxy_GetIPRateLimiter(t *testing.T) {
	cfg := DefaultConfig()
	p := &Proxy{
		config: cfg,
	}

	limiter1 := p.GetIPRateLimiter("192.168.1.1")
	require.NotNil(t, limiter1)

	// Same IP should return the same limiter
	limiter2 := p.GetIPRateLimiter("192.168.1.1")
	assert.Equal(t, limiter1, limiter2)

	// Different IP should return a different limiter instance
	limiter3 := p.GetIPRateLimiter("10.0.0.1")
	assert.False(t, limiter1 == limiter3, "different IPs should have different limiter instances")
}

func TestProxy_AllowIP_Disabled(t *testing.T) {
	cfg := DefaultConfig()
	cfg.RateLimit.PerIPLimit = false
	p := &Proxy{
		config: cfg,
	}

	// Should always allow when disabled
	assert.True(t, p.AllowIP("192.168.1.1"))
}

func TestProxy_AllowIP_RateLimited(t *testing.T) {
	cfg := DefaultConfig()
	cfg.RateLimit.PerIPLimit = true
	cfg.RateLimit.PerIPRequestsPerSecond = 1
	cfg.RateLimit.BurstSize = 10 // burst/10 = 1
	p := &Proxy{
		config: cfg,
	}

	// First request should be allowed
	assert.True(t, p.AllowIP("192.168.1.1"))

	// Immediate second request should be rate limited (rate=1/s, burst=1)
	assert.False(t, p.AllowIP("192.168.1.1"))
}

// TestResponseBlockPanicIsAnUnknownBlock: a panic of the shared latest block
// read leaves the number unknown, as a failed read does.
func TestResponseBlockPanicIsAnUnknownBlock(t *testing.T) {
	p := newTestProxy(t, &fakeNode{}, nil)
	core, logs := observer.New(zap.ErrorLevel)
	p.logger = zap.New(core)
	p.ethClient = nil

	assert.Zero(t, p.responseBlock(t.Context(), nil))
	assert.Equal(t, 1, logs.Len())
}
