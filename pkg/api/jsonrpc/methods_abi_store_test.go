package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	storedEventABI = `[{"type":"event","name":"Stored","inputs":[]}]`
	newEventABI    = `[{"type":"event","name":"New","inputs":[]}]`
)

var storedABIAddress = common.Address{19: 1}

// refusingABIStore holds one ABI and refuses every change.
type refusingABIStore struct{ port.QueryStore }

var errABIWrite = errors.New("write refused")

func (refusingABIStore) ListABIs(context.Context) ([]common.Address, error) {
	return []common.Address{storedABIAddress}, nil
}

func (refusingABIStore) GetABI(context.Context, common.Address) ([]byte, error) {
	return []byte(storedEventABI), nil
}

func (refusingABIStore) SetABI(context.Context, common.Address, []byte) error { return errABIWrite }

func (refusingABIStore) DeleteABI(context.Context, common.Address) error { return errABIWrite }

// TestRefusedABIChangeLeavesTheDecoder: a handler made alone decodes with the
// stored ABI, and still does after a change the store refused.
func TestRefusedABIChangeLeavesTheDecoder(t *testing.T) {
	h := NewHandler(refusingABIStore{}, zap.NewNop())
	defer h.Close()
	held := func() string {
		contract, err := h.abiDecoder.GetABI(storedABIAddress)
		require.NoError(t, err)
		return contract.ABI
	}
	require.Equal(t, storedEventABI, held())

	for _, method := range []string{"setContractABI", "deleteContractABI"} {
		params := json.RawMessage(fmt.Sprintf(`[{"address":%q,"abi":%q}]`, storedABIAddress.Hex(), newEventABI))
		_, rpcErr := h.HandleMethod(keyContext("abi", middleware.ScopeAdminABI), method, params)
		require.NotNil(t, rpcErr, method)
		assert.Equal(t, InternalError, rpcErr.Code, method)
		assert.Equal(t, storedEventABI, held(), method)
	}
}
