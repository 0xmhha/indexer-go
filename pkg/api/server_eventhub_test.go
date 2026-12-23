package api

import (
	"net/http"
	"testing"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/stretchr/testify/assert"
)

// TestEventHubPathIsNotServed: the /ws event hub was removed, so /ws answers
// 404 while the GraphQL subscription path stays registered.
func TestEventHubPathIsNotServed(t *testing.T) {
	multi := func() *ServerOptions {
		return &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})}
	}
	for name, s := range map[string]*Server{
		"single": asmServer(t, asmConfig(), &asmStore{}, &ServerOptions{}),
		"multi":  asmServer(t, asmConfig(), nil, multi()),
	} {
		assert.Equal(t, http.StatusNotFound, asmDo(s, http.MethodGet, "/ws", "").Code, name)
		path := "/graphql/ws"
		if name == "multi" {
			path = "/chains/a/graphql/ws"
		}
		assert.NotEqual(t, http.StatusNotFound, asmDo(s, http.MethodGet, path, "").Code, name)
	}
}
