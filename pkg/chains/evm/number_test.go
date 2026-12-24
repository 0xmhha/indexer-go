package evm_test

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

func blockWithNumber(t *testing.T, src *rawSource, n uint64, mutate func(map[string]any)) json.RawMessage {
	t.Helper()
	var blk map[string]any
	require.NoError(t, json.Unmarshal(src.block(t, n), &blk))
	mutate(blk)
	out, err := json.Marshal(blk)
	require.NoError(t, err)
	return out
}

func TestDecodeBlockRejectsOversizedNumber(t *testing.T) {
	src := dial(t, testchain.BuildDefault())
	raw := blockWithNumber(t, src, 2, func(b map[string]any) { b["number"] = "0x10000000000000001" })

	for name, p := range map[string]*evm.Profile{
		"hash check on":  evm.New("evm-test"),
		"hash check off": evm.New("evm-test", evm.WithHeaderHashCheck(false)),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := p.DecodeBlock(raw)
			require.ErrorIs(t, err, evm.ErrInvalidHeaderNumber)
		})
	}
}

// TestDecodeBlockRejectsMissingNumber is a regression test: go-ethereum's
// header decoder already refuses a header without a number.
func TestDecodeBlockRejectsMissingNumber(t *testing.T) {
	src := dial(t, testchain.BuildDefault())
	for name, mutate := range map[string]func(map[string]any){
		"absent": func(b map[string]any) { delete(b, "number") },
		"null":   func(b map[string]any) { b["number"] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			raw := blockWithNumber(t, src, 2, mutate)
			require.NotPanics(t, func() {
				_, err := evm.New("evm-test", evm.WithHeaderHashCheck(false)).DecodeBlock(raw)
				require.Error(t, err)
			})
		})
	}
}

func TestDecodeBlockRLPRejectsOversizedNumber(t *testing.T) {
	sc := testchain.BuildDefault()
	blk := sc.Chain.Block(2)
	head := blk.Block.Header()
	head.Number = new(big.Int).Add(new(big.Int).SetUint64(2), new(big.Int).Lsh(big.NewInt(1), 64))
	header, err := rlp.EncodeToBytes(head)
	require.NoError(t, err)
	body, err := rlp.EncodeToBytes(blk.Block.Body())
	require.NoError(t, err)

	_, err = evm.New("evm-test").DecodeBlockRLP(header, body)
	require.ErrorIs(t, err, evm.ErrInvalidHeaderNumber)
}
