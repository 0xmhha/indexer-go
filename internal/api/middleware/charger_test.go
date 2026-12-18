package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

func TestChargeFromWithoutLimiterAlwaysAllows(t *testing.T) {
	assert.True(t, ChargeFrom(context.Background())(1_000_000))
}

func TestRateLimitInstallsChargerForTheClient(t *testing.T) {
	limiter := NewRateLimiter(1, 5, zap.NewNop())
	defer limiter.Stop()
	var charged []bool
	h := limiter.Middleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		charge := ChargeFrom(r.Context())
		charged = append(charged, charge(3), charge(3), charge(1))
	}))
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "192.0.2.1:1"
	h.ServeHTTP(httptest.NewRecorder(), r)
	// The request took 1 of 5 tokens: 3 fit, a second 3 does not (and takes none), 1 still fits.
	assert.Equal(t, []bool{true, false, true}, charged)
}
