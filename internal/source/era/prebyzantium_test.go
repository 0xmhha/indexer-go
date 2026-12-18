package era

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/source"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// TestPreByzantiumEraReceiptFails: an era1 block whose receipts hold state
// roots must stop with a pre-Byzantium error, not return Status 0 receipts and
// not be reported as a receipt/transaction mismatch.
func TestPreByzantiumEraReceiptFails(t *testing.T) {
	sc := testchain.BuildDefault()
	var n uint64
	var blk *testchain.Block
	for i := uint64(0); i <= sc.Chain.Head(); i++ {
		if b := sc.Chain.Block(i); len(b.Receipts) > 0 {
			n, blk = i, b
			break
		}
	}
	require.NotNil(t, blk, "scenario has no block with receipts")

	header, err := rlp.EncodeToBytes(blk.Block.Header())
	require.NoError(t, err)
	body, err := rlp.EncodeToBytes(blk.Block.Body())
	require.NoError(t, err)
	old := make(types.Receipts, len(blk.Receipts))
	for i, r := range blk.Receipts {
		old[i] = &types.Receipt{Type: r.Type, PostState: common.HexToHash("0x11").Bytes(), CumulativeGasUsed: r.CumulativeGasUsed}
	}
	receipts, err := rlp.EncodeToBytes(old)
	require.NoError(t, err)

	dir := t.TempDir()
	writeEra1(t, filepath.Join(dir, "x.era1"), n, []RawBlock{{Number: n, Header: header, Body: body, Receipts: receipts}}, false)
	s, err := OpenDir(dir, evm.New("test"))
	require.NoError(t, err)
	defer func() { require.NoError(t, s.Close()) }()

	_, rs, err := s.BlockWithReceipts(context.Background(), n)
	require.ErrorIs(t, err, chains.ErrPreByzantiumReceipt, "got %d receipts", len(rs))
	require.NotErrorIs(t, err, source.ErrInconsistentReceipts)
}
