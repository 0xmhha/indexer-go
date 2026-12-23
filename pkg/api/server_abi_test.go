package api

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

const (
	abiPingedJSON = `[{"type":"event","name":"Pinged","anonymous":false,"inputs":[{"indexed":false,"name":"value","type":"uint256"}]}]`
	abiDecodedLog = `{ logs(filter: {address: "0x00000000000000000000000000000000000000c1"}, decode: true) { nodes { decoded { eventName } } } }`
	abiAnswerOn   = `{"data":{"logs":{"nodes":[{"decoded":{"eventName":"Pinged"}}]}}}`
	abiAnswerOff  = `{"data":{"logs":{"nodes":[{"decoded":null}]}}}`
)

var abiContract = common.HexToAddress("0x00000000000000000000000000000000000000c1")

// abiStore counts how often the stored ABIs are listed, which every load does
// once.
type abiStore struct {
	*storage.PebbleStorage
	lists atomic.Int32
}

func (s *abiStore) ListABIs(ctx context.Context) ([]common.Address, error) {
	s.lists.Add(1)
	return s.PebbleStorage.ListABIs(ctx)
}

// newABIStore holds one log of an event no built-in signature knows.
func newABIStore(t *testing.T) *abiStore {
	t.Helper()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	ctx := context.Background()
	require.NoError(t, db.IndexLogs(ctx, []*model.Log{{
		Address:     abiContract,
		Topics:      []common.Hash{crypto.Keccak256Hash([]byte("Pinged(uint256)"))},
		Data:        common.BigToHash(common.Big1).Bytes(),
		BlockNumber: 1,
	}}))
	require.NoError(t, db.SetLatestHeight(ctx, 1))
	return &abiStore{PebbleStorage: db}
}

func abiConfig(mutate ...func(*Config)) *Config {
	return asmConfig(append([]func(*Config){func(c *Config) {
		c.APIKeys = map[string]string{asmKey: "abi"}
		c.KeyScopes = map[string][]string{"abi": {"admin_abi"}}
	}}, mutate...)...)
}

// abiCall calls an ABI method that must succeed.
func abiCall(t *testing.T, s *Server, path, method string, withABI bool) {
	t.Helper()
	param := fmt.Sprintf(`"address":%q`, abiContract.Hex())
	if withABI {
		param += fmt.Sprintf(`,"abi":%q`, abiPingedJSON)
	}
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":[{%s}]}`, method, param)
	got := asmDo(s, http.MethodPost, path, body, "X-API-Key", asmKey).Body.String()
	require.Contains(t, got, `"success":true`)
}

// TestABIChangeReachesGraphQL: an ABI set or removed through JSON-RPC decodes
// logs in GraphQL from the next request on.
func TestABIChangeReachesGraphQL(t *testing.T) {
	store := newABIStore(t)
	s := asmServer(t, abiConfig(), store, nil)

	assert.JSONEq(t, abiAnswerOff, asmGraphQL(s, "/graphql", abiDecodedLog))
	abiCall(t, s, "/rpc", "setContractABI", true)
	assert.JSONEq(t, abiAnswerOn, asmGraphQL(s, "/graphql", abiDecodedLog))
	abiCall(t, s, "/rpc", "deleteContractABI", false)
	assert.JSONEq(t, abiAnswerOff, asmGraphQL(s, "/graphql", abiDecodedLog))
}

// TestABIChainsStaySeparate: a chain's ABI change decodes nothing on another.
func TestABIChainsStaySeparate(t *testing.T) {
	a, b := newABIStore(t), newABIStore(t)
	s := asmServer(t, abiConfig(), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": a, "b": b})})

	assert.JSONEq(t, abiAnswerOff, asmGraphQL(s, "/chains/b/graphql", abiDecodedLog))
	abiCall(t, s, "/chains/a/rpc", "setContractABI", true)
	assert.JSONEq(t, abiAnswerOn, asmGraphQL(s, "/chains/a/graphql", abiDecodedLog))
	assert.JSONEq(t, abiAnswerOff, asmGraphQL(s, "/chains/b/graphql", abiDecodedLog))
	assert.EqualValues(t, 1, a.lists.Load(), "chain a loads its ABIs once")
	assert.EqualValues(t, 1, b.lists.Load(), "chain b loads its ABIs once")
}

// TestABILoadedOncePerChain: every way the server is assembled loads the
// stored ABIs once, REST's own GraphQL handler included.
func TestABILoadedOncePerChain(t *testing.T) {
	proxy, _ := asmNode(t)
	tests := []struct {
		name string
		cfg  *Config
		opts *ServerOptions
	}{
		{"all APIs", abiConfig(), nil},
		{"REST apart from a GraphQL handler with the RPC proxy", abiConfig(), &ServerOptions{RPCProxy: proxy}},
		{"GraphQL off", abiConfig(func(c *Config) { c.EnableGraphQL = false }), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newABIStore(t)
			asmServer(t, tt.cfg, store, tt.opts)
			assert.EqualValues(t, 1, store.lists.Load())
		})
	}
}
