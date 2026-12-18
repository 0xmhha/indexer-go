package middleware

import "context"

type clientAddrKey struct{}

// WithClientAddr returns ctx carrying addr as the address of the request's
// client: the value the rate limit keys on.
func WithClientAddr(ctx context.Context, addr string) context.Context {
	return context.WithValue(ctx, clientAddrKey{}, addr)
}

// ClientAddrFrom returns the client address of ctx. It reports false when
// no ClientIP middleware ran (internal calls, tests).
func ClientAddrFrom(ctx context.Context) (string, bool) {
	addr, ok := ctx.Value(clientAddrKey{}).(string)
	return addr, ok && addr != ""
}
