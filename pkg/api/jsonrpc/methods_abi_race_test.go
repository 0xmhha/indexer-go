package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// yieldingABIStore gives other goroutines a turn between a write and its
// return, where a concurrent change can come in.
type yieldingABIStore struct {
	port.QueryStore
	mu   sync.Mutex
	abis map[common.Address][]byte
}

func (s *yieldingABIStore) SetABI(_ context.Context, address common.Address, abiJSON []byte) error {
	s.mu.Lock()
	s.abis[address] = abiJSON
	s.mu.Unlock()
	runtime.Gosched()
	return nil
}

func (s *yieldingABIStore) DeleteABI(_ context.Context, address common.Address) error {
	s.mu.Lock()
	delete(s.abis, address)
	s.mu.Unlock()
	runtime.Gosched()
	return nil
}

func (s *yieldingABIStore) ListABIs(context.Context) ([]common.Address, error) { return nil, nil }

func (s *yieldingABIStore) stored(address common.Address) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.abis[address])
}

// TestABIConcurrentChanges: after concurrent sets and removals of one
// contract's ABI, the decoder holds what the store holds.
func TestABIConcurrentChanges(t *testing.T) {
	const rounds = 20
	store := &yieldingABIStore{abis: map[common.Address][]byte{}}
	h := NewHandler(store, zap.NewNop())
	defer h.Close()
	address := common.Address{19: 1}
	call := func(method, abiJSON string) {
		params, err := json.Marshal([]map[string]string{{"address": address.Hex(), "abi": abiJSON}})
		assert.NoError(t, err)
		_, rpcErr := h.HandleMethod(keyContext("abi", middleware.ScopeAdminABI), method, params)
		assert.Nil(t, rpcErr)
	}

	for round := range rounds {
		var wg sync.WaitGroup
		for i := range 2 {
			abiJSON := fmt.Sprintf(`[{"type":"event","name":"E%d","inputs":[]}]`, i)
			wg.Go(func() { call("setContractABI", abiJSON) })
		}
		wg.Go(func() { call("deleteContractABI", "") })
		wg.Go(func() {
			_, _ = h.HandleMethod(context.Background(), "decodeLog",
				json.RawMessage(fmt.Sprintf(`[{"address":%q,"topics":["0x01"]}]`, address.Hex())))
		})
		wg.Wait()

		held := ""
		if contract, err := h.abiDecoder.GetABI(address); err == nil {
			held = contract.ABI
		}
		require.Equal(t, store.stored(address), held, "round %d", round)
	}
}
