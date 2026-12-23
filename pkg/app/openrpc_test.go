package app

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// With the chain extensions linked in, rpc.discover still lists every
// registered method; those registered without a description are marked.
func TestDiscoverListsChainMethods(t *testing.T) {
	st, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()
	srv := jsonrpc.NewServer(st, zap.NewNop())
	t.Cleanup(srv.Close)

	result, rpcErr := srv.HandleMethodDirect(t.Context(), "rpc.discover", nil)
	require.Nil(t, rpcErr)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var doc struct {
		Methods []struct {
			Name         string `json:"name"`
			Undocumented bool   `json:"x-undocumented"`
		} `json:"methods"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))

	var names, undocumented []string
	for _, m := range doc.Methods {
		names = append(names, m.Name)
		if m.Undocumented {
			undocumented = append(undocumented, m.Name)
		}
	}
	assert.Equal(t, srv.MethodNames(), names)
	assert.Contains(t, undocumented, "getTotalSupply")
	assert.Contains(t, undocumented, "getWBFTBlockExtra")
	assert.NotContains(t, undocumented, "getBlock")
}
