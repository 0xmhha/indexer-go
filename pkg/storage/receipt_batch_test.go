package storage

import (
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port/porttest"
)

func TestReceiptBatchErrors(t *testing.T) {
	porttest.ReceiptBatchErrors(t, func(t *testing.T) any { return newTestPebble(t) },
		func(t *testing.T, store any, tx common.Hash) {
			require.NoError(t, store.(*PebbleStorage).db.Set(ReceiptKey(tx), []byte{0xff, 0xff, 0xff}, pebble.Sync))
		})
}
