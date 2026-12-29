package stablenet_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/x/stablenet"
)

// TestRecordedBlocksMatchTheirHeaders: the recorded blocks match their
// headers, block 33 with a fee delegation transaction among them.
func TestRecordedBlocksMatchTheirHeaders(t *testing.T) {
	v := loadVectors(t)
	require.Len(t, v.Blocks, 5)
	p := stablenet.New()
	for n, raw := range v.Blocks {
		b, err := p.DecodeBlock(raw)
		require.NoError(t, err)
		var rs []*model.Receipt
		if receipts, ok := v.Receipts[n]; ok {
			rs, err = p.DecodeReceipts(receipts)
			require.NoError(t, err)
		}
		require.Len(t, rs, len(b.Transactions), "block %s", n)

		report, err := chains.VerifyCommitments(b, rs, chains.CommitmentRules{RefuseUnknownTxTypes: true})
		require.NoError(t, err, "block %s", n)
		require.Equal(t, chains.CommitmentReport{}, report, "block %s", n)
		require.NoError(t, chains.CheckLogsBloom(rs), "block %s", n)
	}
}
