package rpcpool

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// secretEndpoint puts fake credentials into every part of a node URL that
// providers use for them.
func secretEndpoint(base string) string {
	return strings.Replace(base, "http://", "http://user:secret@", 1) + "/v2/api_key_123?token=x"
}

func TestEndpointSecretsStayOutOfStatusLogsAndErrors(t *testing.T) {
	n := newNode(t, 1)
	n.status.Store(503)
	core, logs := observer.New(zap.WarnLevel)
	p, err := New(Config{Endpoints: []string{secretEndpoint(n.srv.URL)}, Logger: zap.New(core)})
	require.NoError(t, err)

	_, callErr := call(t, p)
	require.Error(t, callErr)

	var seen []string
	seen = append(seen, callErr.Error())
	for _, st := range p.Status() {
		seen = append(seen, st.URL)
	}
	for _, e := range logs.All() {
		seen = append(seen, e.Message)
		for _, f := range e.Context {
			seen = append(seen, f.String, fmt.Sprint(f.Interface))
		}
	}
	require.NotEmpty(t, logs.All(), "the failing endpoint is logged")
	for _, s := range seen {
		assert.NotContains(t, s, "api_key_123")
		assert.NotContains(t, s, "secret")
		assert.NotContains(t, s, "token=x")
	}
}
