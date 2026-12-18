package middleware

import (
	"context"
	"errors"
	"fmt"
)

// Scope is a permission an API key can hold. A scope is granted to a key's
// label in the configuration (api.key_scopes).
type Scope string

const (
	// ScopePublicRead covers the open read API. It needs no key.
	ScopePublicRead Scope = "public_read"
	// ScopeAgentRead is reserved for read access by agents (MCP). Nothing
	// enforces it yet.
	ScopeAgentRead Scope = "agent_read"
	// ScopeNotifyWrite allows the notification API (settings, streams).
	ScopeNotifyWrite Scope = "notify_write"
	// ScopeAdminABI allows setting and deleting contract ABIs and
	// registering contracts.
	ScopeAdminABI Scope = "admin_abi"
	// ScopeAdminVerify is reserved for administrative verification. Source
	// verification itself stays public.
	ScopeAdminVerify Scope = "admin_verify"
	// ScopeOpsAdmin allows operational endpoints such as /subscribers.
	ScopeOpsAdmin Scope = "ops_admin"
)

var knownScopes = map[Scope]bool{
	ScopePublicRead: true, ScopeAgentRead: true, ScopeNotifyWrite: true,
	ScopeAdminABI: true, ScopeAdminVerify: true, ScopeOpsAdmin: true,
}

// DefaultScopes are the scopes of a key whose label has no entry in
// api.key_scopes. They keep the notification API working as before; every
// other scope has to be granted explicitly.
func DefaultScopes() []Scope { return []Scope{ScopeNotifyWrite} }

// Errors returned by RequireScope.
var (
	// ErrNoAPIKey means the request carried no accepted API key.
	ErrNoAPIKey = errors.New("API key required")
	// ErrMissingScope means the key lacks the required scope.
	ErrMissingScope = errors.New("API key lacks the required scope")
)

// ParseScope returns the scope named s, or an error for an unknown name.
func ParseScope(s string) (Scope, error) {
	sc := Scope(s)
	if !knownScopes[sc] {
		return "", fmt.Errorf("unknown scope %q", s)
	}
	return sc, nil
}

// ParseScopes parses scope names.
func ParseScopes(names []string) ([]Scope, error) {
	out := make([]Scope, 0, len(names))
	for _, n := range names {
		sc, err := ParseScope(n)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, nil
}

type scopesContextKey struct{}

// WithAPIKeyScopes returns ctx carrying the scopes of the accepted key.
func WithAPIKeyScopes(ctx context.Context, scopes []Scope) context.Context {
	return context.WithValue(ctx, scopesContextKey{}, scopes)
}

// scopesFor returns the scopes granted to label: its entry in granted, or
// DefaultScopes when it has none.
func scopesFor(granted map[string][]Scope, label string) []Scope {
	if s, ok := granted[label]; ok {
		return s
	}
	return DefaultScopes()
}

// HasScope reports whether the request's key holds scope. A request
// without an accepted key holds none. A key whose scopes were not loaded
// into ctx (WithAPIKeyLabel) holds DefaultScopes.
func HasScope(ctx context.Context, scope Scope) bool {
	return RequireScope(ctx, scope) == nil
}

// RequireScope returns nil when the request's key holds scope, ErrNoAPIKey
// when it has no accepted key and ErrMissingScope when the key lacks the
// scope. It denies by default.
func RequireScope(ctx context.Context, scope Scope) error {
	if _, ok := APIKeyFromContext(ctx); !ok {
		return ErrNoAPIKey
	}
	scopes, loaded := ctx.Value(scopesContextKey{}).([]Scope)
	if !loaded {
		scopes = DefaultScopes()
	}
	for _, s := range scopes {
		if s == scope {
			return nil
		}
	}
	return ErrMissingScope
}
