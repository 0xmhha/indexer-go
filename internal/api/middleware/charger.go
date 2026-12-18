package middleware

import "context"

// Charger takes n more tokens from the rate limit of the request's client.
// It reports false when the limit does not allow them, taking none.
type Charger func(n int) bool

type chargerKey struct{}

// WithCharger returns ctx carrying c, for a handler that does more work than
// the one token the middleware took for the request (a JSON-RPC batch).
func WithCharger(ctx context.Context, c Charger) context.Context {
	return context.WithValue(ctx, chargerKey{}, c)
}

// ChargeFrom returns the Charger of ctx. Without one (no rate limit is
// installed) it returns a Charger that always allows.
func ChargeFrom(ctx context.Context) Charger {
	if c, ok := ctx.Value(chargerKey{}).(Charger); ok {
		return c
	}
	return func(int) bool { return true }
}
