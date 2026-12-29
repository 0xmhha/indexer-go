package api

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

// leavingMinters fails an allowance read once the caller left in it.
type leavingMinters struct {
	mockSystemContractStorage
	leave context.CancelFunc
	reads int
}

func (m *leavingMinters) GetMinterAllowance(ctx context.Context, _ common.Address) (*big.Int, error) {
	m.reads++
	m.leave()
	return nil, ctx.Err()
}

func TestActiveMintersStopWhenTheContextEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := &leavingMinters{leave: cancel}
	store.minters = []common.Address{{1}, {2}, {3}}
	h := &rpcHandler{storage: store, logger: zap.NewNop()}

	result, rpcErr := h.getActiveMinters(ctx, nil)
	assert.NotNil(t, rpcErr)
	assert.Nil(t, result, "answered part of a list")
	assert.Equal(t, 1, store.reads)
}
