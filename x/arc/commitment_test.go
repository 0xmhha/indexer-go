package arc_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/x/arc"
)

// TestRecordedBlocksMatchTheirHeaders: the values computed from the recorded
// testnet blocks and receipts equal the ones in their headers.
func TestRecordedBlocksMatchTheirHeaders(t *testing.T) {
	p := arc.New()
	for _, height := range []uint64{66904957, 67017992, 67018549, 67018552, 67018564} {
		raw, err := os.ReadFile(fmt.Sprintf("testdata/block-%d.json", height))
		require.NoError(t, err)
		b, err := p.DecodeBlock(raw)
		require.NoError(t, err)
		raw, err = os.ReadFile(fmt.Sprintf("testdata/receipts-%d.json", height))
		require.NoError(t, err)
		rs, err := p.DecodeReceipts(raw)
		require.NoError(t, err)
		require.NotEmpty(t, rs)

		report, err := chains.VerifyCommitments(b, rs, chains.CommitmentRules{RefuseUnknownTxTypes: true})
		require.NoError(t, err, "block %d", height)
		require.Equal(t, chains.CommitmentReport{}, report, "block %d", height)
		require.NoError(t, chains.CheckLogsBloom(rs), "block %d", height)
	}
}
