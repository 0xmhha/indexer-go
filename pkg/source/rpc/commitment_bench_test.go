package rpc_test

import (
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// BenchmarkVerifyCommitments compares a block with its header, next to
// decoding the same block's receipts, which every read does anyway. Each
// transaction is a transfer whose receipt holds one log of three topics.
func BenchmarkVerifyCommitments(b *testing.B) {
	for _, txs := range []int{0, 100, 1000} {
		a, to := testchain.NewAccount(1), testchain.NewAccount(2).Address
		chain := testchain.NewChain(testchain.DefaultChainID, map[common.Address]*big.Int{a.Address: new(big.Int).Lsh(big.NewInt(1), 90)})
		specs := make([]testchain.TxSpec, txs)
		for i := range specs {
			specs[i] = testchain.TxSpec{From: a,
				Tx: &types.DynamicFeeTx{To: &to, Gas: 21_000, GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(2_000_000_000)},
				Logs: []*types.Log{{Address: to, Data: make([]byte, 32),
					Topics: []common.Hash{{1}, common.BytesToHash(a.Address.Bytes()), common.BytesToHash(to.Bytes())}}}}
		}
		chain.AddBlock(specs...)
		rawBlock, rawReceipts := recordedAnswers(b, chain, 1)
		p := evm.New("evm-bench")
		block, err := p.DecodeBlock(rawBlock)
		require.NoError(b, err)
		receipts, err := p.DecodeReceipts(rawReceipts)
		require.NoError(b, err)

		b.Run(fmt.Sprintf("verify/txs=%d", txs), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := chains.VerifyCommitments(block, receipts, chains.CommitmentRules{}); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("decode_receipts/txs=%d", txs), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := p.DecodeReceipts(rawReceipts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
