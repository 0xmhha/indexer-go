package porttest

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Corrupt overwrites the stored receipt of a transaction with bytes that do
// not decode. No port can do this, so each adapter supplies its own.
type Corrupt func(t *testing.T, store any, tx common.Hash)

// ReceiptBatchErrors checks the error GetReceipts returns when some receipts
// are missing and another cannot be read: a failure that is not ErrNotFound
// wins over ErrNotFound wherever it sits, so a caller that sees ErrNotFound
// knows every nil item is a missing receipt.
func ReceiptBatchErrors(t *testing.T, newStore NewStore, corrupt Corrupt) {
	t.Helper()
	ctx := context.Background()
	c := newChain(5)
	s := open[readerStore](t, newStore)
	c.write(t, s)
	good, bad := c.Blocks[1].Transactions[0].Hash, c.Blocks[4].Transactions[1].Hash
	missing := fixtureHash("missing", 0)
	corrupt(t, s, bad)

	for name, hashes := range map[string][]common.Hash{
		"missing first": {missing, bad, good},
		"missing last":  {good, bad, missing},
	} {
		t.Run(name, func(t *testing.T) {
			rs, err := s.GetReceipts(ctx, hashes)
			require.Error(t, err)
			assert.NotErrorIs(t, err, port.ErrNotFound)
			require.Len(t, rs, len(hashes))
			for i, h := range hashes {
				if h == good {
					require.NotNil(t, rs[i], "a readable item is returned with the error")
					assert.Equal(t, good, rs[i].TxHash)
				} else {
					assert.Nil(t, rs[i])
				}
			}
		})
	}
}
