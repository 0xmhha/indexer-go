package jsonrpc

import (
	"context"
	"encoding/json"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
)

// BenchmarkBlockEncoding compares the v1 maps with the v2 encoder on a block
// of 200 transactions with their transaction objects, as far as JSON bytes.
// It is for information; there is no threshold.
func BenchmarkBlockEncoding(b *testing.B) {
	to := common.HexToAddress("0xabc")
	n := big.NewInt(1_000_000_000)
	block := &model.Block{Number: 100, Hash: common.HexToHash("0x1"), BaseFee: n, Difficulty: new(big.Int), Bloom: make([]byte, 256), Size: 50_000}
	for i := range 200 {
		block.Transactions = append(block.Transactions, &model.Transaction{
			Hash: common.BigToHash(big.NewInt(int64(i + 1))), Type: types.DynamicFeeTxType, ChainID: big.NewInt(1), Nonce: uint64(i),
			To: &to, Value: n, Gas: 100_000, GasPrice: n, GasTipCap: n, GasFeeCap: n, Input: make([]byte, 68),
			Signature: model.Signature{V: big.NewInt(1), R: n, S: n}, BlockHash: block.Hash, BlockNumber: 100, Index: uint(i),
		})
	}
	b.Run("v1", func(b *testing.B) {
		h := &Handler{}
		b.ReportAllocs()
		for b.Loop() {
			out := h.blockToJSON(block)
			txs := make([]interface{}, len(block.Transactions))
			for i, tx := range block.Transactions {
				txs[i] = h.transactionToJSON(context.Background(), tx, nil)
			}
			out["transactions"] = txs
			_, err := json.Marshal(out)
			require.NoError(b, err)
		}
	})
	b.Run("v2", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, err := jsonv2.Block(block, jsonv2.BlockOptions{FullTransactions: true})
			require.NoError(b, err)
		}
	})
}
