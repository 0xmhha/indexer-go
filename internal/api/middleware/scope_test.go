package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestParseScope(t *testing.T) {
	for _, ok := range []string{"public_read", "agent_read", "notify_write", "admin_abi", "admin_verify", "ops_admin"} {
		sc, err := ParseScope(ok)
		require.NoError(t, err, ok)
		assert.Equal(t, Scope(ok), sc)
	}
	for _, bad := range []string{"", "admin", "OPS_ADMIN", "ops_admin ", "*"} {
		_, err := ParseScope(bad)
		assert.Error(t, err, bad)
	}
	_, err := ParseScopes([]string{"ops_admin", "nope"})
	assert.Error(t, err)
}

func TestRequireScope(t *testing.T) {
	anon := context.Background()
	labeled := WithAPIKeyLabel(anon, "k")
	tests := []struct {
		name  string
		ctx   context.Context
		scope Scope
		want  error
	}{
		{"anonymous", anon, ScopeNotifyWrite, ErrNoAPIKey},
		{"label without loaded scopes gets the default", labeled, ScopeNotifyWrite, nil},
		{"default does not include admin", labeled, ScopeAdminABI, ErrMissingScope},
		{"default does not include ops", labeled, ScopeOpsAdmin, ErrMissingScope},
		{"granted", WithAPIKeyScopes(labeled, []Scope{ScopeAdminABI}), ScopeAdminABI, nil},
		{"granted another", WithAPIKeyScopes(labeled, []Scope{ScopeAdminABI}), ScopeNotifyWrite, ErrMissingScope},
		{"empty grant denies", WithAPIKeyScopes(labeled, []Scope{}), ScopeNotifyWrite, ErrMissingScope},
		{"scopes without a key deny", WithAPIKeyScopes(anon, []Scope{ScopeOpsAdmin}), ScopeOpsAdmin, ErrNoAPIKey},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := RequireScope(tc.ctx, tc.scope)
			if tc.want == nil {
				assert.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, tc.want)
			}
			assert.Equal(t, tc.want == nil, HasScope(tc.ctx, tc.scope))
		})
	}
}

// seen reports what a handler behind the middleware observed.
func scopeProbe(scope Scope, got *error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = RequireScope(r.Context(), scope)
	})
}

func TestMiddlewareLoadsScopes(t *testing.T) {
	const keyOps, keyPlain = "fake-ops-key-0123456789abcd", "fake-plain-key-0123456789ab"
	keys := map[string]string{keyOps: "ops", keyPlain: "plain"}
	scopes := map[string][]Scope{"ops": {ScopeOpsAdmin}}
	logger := zap.NewNop()

	mws := map[string]func(http.Handler) http.Handler{
		"auth":     APIKeyAuth(AuthConfig{APIKeys: keys, KeyScopes: scopes}, logger),
		"identify": APIKeyIdentifyScoped(keys, scopes, logger),
	}
	for name, mw := range mws {
		t.Run(name, func(t *testing.T) {
			var got error
			do := func(key string, scope Scope) error {
				got = ErrNoAPIKey
				req := httptest.NewRequest(http.MethodGet, "/x", nil)
				if key != "" {
					req.Header.Set(APIKeyHeader, key)
				}
				mw(scopeProbe(scope, &got)).ServeHTTP(httptest.NewRecorder(), req)
				return got
			}
			assert.NoError(t, do(keyOps, ScopeOpsAdmin))
			assert.ErrorIs(t, do(keyOps, ScopeNotifyWrite), ErrMissingScope, "an entry replaces the default")
			assert.NoError(t, do(keyPlain, ScopeNotifyWrite), "no entry: default scopes")
			assert.ErrorIs(t, do(keyPlain, ScopeOpsAdmin), ErrMissingScope)
			if name == "identify" {
				assert.ErrorIs(t, do("", ScopeNotifyWrite), ErrNoAPIKey)
			}
		})
	}
}
