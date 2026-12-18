package evm

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// preByzantiumReceipt is a receipt as blocks before Byzantium carry it: a
// 32-byte post-state root where later blocks have a status.
func preByzantiumReceipt() *types.Receipt {
	return &types.Receipt{
		Type:              types.LegacyTxType,
		PostState:         common.HexToHash("0x11").Bytes(),
		CumulativeGasUsed: 21000,
	}
}

// TestPreByzantiumBinaryReceiptFails: a 32-byte post-state root must not be
// stored as a failed transaction (Status 0).
func TestPreByzantiumBinaryReceiptFails(t *testing.T) {
	enc, err := rlp.EncodeToBytes(preByzantiumReceipt())
	require.NoError(t, err)
	_, err = defaultBinaryReceiptDecoder(enc)
	require.ErrorIs(t, err, ErrPreByzantiumReceipt)
}

// TestPreByzantiumDeriveReceiptsFails runs the same receipt through the
// block-level path era1 files use.
func TestPreByzantiumDeriveReceiptsFails(t *testing.T) {
	list, err := rlp.EncodeToBytes([]*types.Receipt{preByzantiumReceipt()})
	require.NoError(t, err)
	b := &model.Block{Number: 7, Transactions: []*model.Transaction{{Type: types.LegacyTxType, GasPrice: big.NewInt(1), GasFeeCap: big.NewInt(1), GasTipCap: big.NewInt(1)}}}
	_, err = New("test").DeriveReceipts(b, list)
	require.ErrorIs(t, err, ErrPreByzantiumReceipt)
	require.ErrorContains(t, err, "block 7 receipt 0")
}

// TestBinaryReceiptStatusForms pins the encodings that stay valid.
func TestBinaryReceiptStatusForms(t *testing.T) {
	for name, tc := range map[string]struct {
		status uint64
	}{"success": {types.ReceiptStatusSuccessful}, "failed": {types.ReceiptStatusFailed}} {
		t.Run(name, func(t *testing.T) {
			enc, err := rlp.EncodeToBytes(&types.Receipt{Type: types.LegacyTxType, Status: tc.status, CumulativeGasUsed: 1})
			require.NoError(t, err)
			r, err := defaultBinaryReceiptDecoder(enc)
			require.NoError(t, err)
			require.Equal(t, tc.status, r.Status)
		})
	}
}

// TestPreByzantiumJSONReceiptFails: eth_getBlockReceipts of an old block has
// "root" and no "status"; today that reads as a failed transaction.
func TestPreByzantiumJSONReceiptFails(t *testing.T) {
	raw := json.RawMessage(`[{
		"root":"0x1100000000000000000000000000000000000000000000000000000000000000",
		"cumulativeGasUsed":"0x5208","gasUsed":"0x5208",
		"logsBloom":"0x` + zeros(512) + `","logs":[],
		"transactionHash":"0x2200000000000000000000000000000000000000000000000000000000000000",
		"transactionIndex":"0x0","blockNumber":"0x1",
		"blockHash":"0x3300000000000000000000000000000000000000000000000000000000000000",
		"type":"0x0"}]`)
	_, err := New("test").DecodeReceipts(raw)
	require.ErrorIs(t, err, ErrPreByzantiumReceipt)
	require.ErrorContains(t, err, "receipt 0")
}

// TestJSONReceiptWithEmptyRootAndStatus: nodes that print an empty root next
// to a status keep working.
func TestJSONReceiptWithEmptyRootAndStatus(t *testing.T) {
	raw := json.RawMessage(`[{"root":"0x","status":"0x1",
		"cumulativeGasUsed":"0x5208","gasUsed":"0x5208",
		"logsBloom":"0x` + zeros(512) + `","logs":[],
		"transactionHash":"0x2200000000000000000000000000000000000000000000000000000000000000",
		"transactionIndex":"0x0","blockNumber":"0x1",
		"blockHash":"0x3300000000000000000000000000000000000000000000000000000000000000",
		"type":"0x0"}]`)
	rs, err := New("test").DecodeReceipts(raw)
	require.NoError(t, err)
	require.EqualValues(t, 1, rs[0].Status)
}

func zeros(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '0'
	}
	return string(b)
}
