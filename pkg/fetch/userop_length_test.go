package fetch

import (
	"math"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/ethereum/go-ethereum/core/types"
)

func abiWord(v *big.Int) []byte { return common.LeftPadBytes(v.Bytes(), 32) }

// TestRevertReasonLengthMustFit: the reason is read only when its length word
// fits in the bytes that follow it.
func TestRevertReasonLengthMustFit(t *testing.T) {
	entryPoint := common.HexToAddress("0x0000000071727De22E5E9d8BAf0edAc6f37da032")
	opHash := common.HexToHash("0xaa")
	beyond := new(big.Int).Lsh(big.NewInt(1), 64)

	for name, tc := range map[string]struct {
		length *big.Int
		want   []byte
	}{
		"well formed":            {big.NewInt(3), []byte("abc")},
		"the whole tail":         {big.NewInt(32), append([]byte("abc"), make([]byte, 29)...)},
		"empty":                  {big.NewInt(0), []byte{}},
		"one byte too long":      {big.NewInt(33), nil},
		"largest uint64":         {new(big.Int).SetUint64(math.MaxUint64), nil},
		"end wraps around":       {new(big.Int).SetUint64(math.MaxUint64 - 90), nil},
		"above the uint64 range": {beyond.Add(beyond, big.NewInt(3)), nil},
	} {
		t.Run(name, func(t *testing.T) {
			data := append(abiWord(big.NewInt(1)), abiWord(big.NewInt(64))...)
			data = append(data, abiWord(tc.length)...)
			data = append(data, common.RightPadBytes([]byte("abc"), 32)...)
			event := make([]byte, 128)
			receipt := &types.Receipt{Logs: []*types.Log{
				{Address: entryPoint, Data: data, Topics: []common.Hash{userop.UserOperationRevertReasonSig, opHash, {}}},
				{Address: entryPoint, Data: event, Topics: []common.Hash{userop.UserOperationEventSig, opHash, {}, {}}},
			}}
			ops := NewUserOpProcessor(zap.NewNop(), nil).parseUserOpsFromReceipt(receipt, entryPoint, "v0.7", common.Address{}, 1, common.Hash{}, time.Unix(0, 0))
			require.Len(t, ops, 1)
			require.Equal(t, tc.want, ops[0].RevertReason)
		})
	}
}
