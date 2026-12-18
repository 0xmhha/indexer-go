package middleware

import (
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"golang.org/x/time/rate"

	"github.com/0xmhha/indexer-go/internal/lru"
)

// maxLimiters is the most client addresses a RateLimiter tracks. Beyond it the
// address unused longest is dropped and gets a new limiter (a full burst)
// when it returns.
const maxLimiters = 1 << 16

// RateLimiter provides IP-based rate limiting with automatic cleanup
type RateLimiter struct {
	limiters   *lru.Cache[string, *limiterEntry]
	rate       rate.Limit
	burst      int
	logger     *zap.Logger
	cleanupTTL time.Duration

	stop     chan struct{}
	stopped  chan struct{}
	stopOnce sync.Once
}

// limiterEntry wraps a rate.Limiter with last-access tracking
type limiterEntry struct {
	limiter *rate.Limiter
	// lastAccess is UnixNano of the last request of the address; the cleanup
	// reads it while requests update it.
	lastAccess atomic.Int64
}

// NewRateLimiter creates a new rate limiter with automatic cleanup
func NewRateLimiter(ratePerSecond float64, burst int, logger *zap.Logger) *RateLimiter {
	cache, err := lru.New[string, *limiterEntry](maxLimiters)
	if err != nil {
		panic(err) // maxLimiters is a positive constant
	}
	rl := &RateLimiter{
		limiters:   cache,
		rate:       rate.Limit(ratePerSecond),
		burst:      burst,
		logger:     logger,
		cleanupTTL: 10 * time.Minute,
		stop:       make(chan struct{}),
		stopped:    make(chan struct{}),
	}
	go rl.autoCleanup()
	return rl
}

// autoCleanup periodically removes stale limiter entries until Stop.
func (rl *RateLimiter) autoCleanup() {
	defer close(rl.stopped)
	ticker := time.NewTicker(rl.cleanupTTL)
	defer ticker.Stop()
	for {
		select {
		case <-rl.stop:
			return
		case <-ticker.C:
			rl.cleanupStaleLimiters()
		}
	}
}

// Stop ends the cleanup goroutine; the limiter keeps limiting. Calling it
// twice is harmless.
func (rl *RateLimiter) Stop() {
	rl.stopOnce.Do(func() { close(rl.stop) })
	<-rl.stopped
}

// Middleware returns the rate limiting middleware of the limiter.
func (rl *RateLimiter) Middleware() func(http.Handler) http.Handler {
	return rateLimitWith(rl, rl.logger)
}

// cleanupStaleLimiters removes limiters that haven't been accessed within the TTL.
// The least recently used end of the cache holds them, so it stops at the first
// limiter still in use.
func (rl *RateLimiter) cleanupStaleLimiters() {
	cutoff := time.Now().Add(-rl.cleanupTTL).UnixNano()
	rl.limiters.RemoveOldestWhile(func(_ string, e *limiterEntry) bool {
		return e.lastAccess.Load() < cutoff
	})
}

// getLimiter returns the rate limiter for a given IP. The cache bounds the
// number of addresses: the one unused longest is dropped for a new one.
func (rl *RateLimiter) getLimiter(ip string) *rate.Limiter {
	now := time.Now().UnixNano()
	if entry, ok := rl.limiters.Get(ip); ok {
		entry.lastAccess.Store(now)
		return entry.limiter
	}
	fresh := &limiterEntry{limiter: rate.NewLimiter(rl.rate, rl.burst)}
	fresh.lastAccess.Store(now)
	// Another request of the same address may have added its limiter since
	// the Get: keep the first, so one address never has two buckets.
	entry, _ := rl.limiters.GetOrAdd(ip, fresh)
	return entry.limiter
}

// Allow checks if a request from the given IP is allowed
func (rl *RateLimiter) Allow(ip string) bool {
	return rl.getLimiter(ip).Allow()
}

// AllowN takes n tokens of the given IP at once, or none: it reports false
// when the IP's bucket holds fewer than n (always, when n exceeds the burst).
func (rl *RateLimiter) AllowN(ip string, n int) bool {
	return rl.getLimiter(ip).AllowN(time.Now(), n)
}

// RateLimit returns a rate limiting middleware over a new limiter, whose
// cleanup goroutine runs for the life of the process; a server that stops
// creates the limiter itself and stops it (RateLimiter.Middleware, Stop).
func RateLimit(ratePerSecond float64, burst int, logger *zap.Logger) func(http.Handler) http.Handler {
	return rateLimitWith(NewRateLimiter(ratePerSecond, burst, logger), logger)
}

func rateLimitWith(limiter *RateLimiter, logger *zap.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := extractClientIP(r)

			if !limiter.Allow(ip) {
				logger.Warn("rate limit exceeded",
					zap.String("ip", ip),
					zap.String("path", r.URL.Path),
				)

				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate limit exceeded","message":"too many requests, please retry later"}`))
				return
			}

			// A handler that does the work of several requests in one (a
			// JSON-RPC batch) takes the tokens of the rest through the charger.
			charge := Charger(func(n int) bool { return limiter.AllowN(ip, n) })
			next.ServeHTTP(w, r.WithContext(WithCharger(r.Context(), charge)))
		})
	}
}

// CleanupLimiters removes old limiters to prevent memory leaks
func (rl *RateLimiter) CleanupLimiters() {
	rl.cleanupStaleLimiters()
}

// LimiterCount returns the number of active limiters
func (rl *RateLimiter) LimiterCount() int { return rl.limiters.Len() }

// extractClientIP returns the client address of the request: the peer of
// the connection, which ClientIP replaces with the forwarded client when
// the peer is a trusted proxy. Forwarding headers are not read here: the
// client can write them.
func extractClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Evictions returns how many addresses were dropped for the size bound.
func (rl *RateLimiter) Evictions() uint64 { return rl.limiters.Evictions() }
