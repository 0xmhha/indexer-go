package rpc_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/source/rpc"
)

// brokenReceipts is a profile whose receipt decoder panics.
type brokenReceipts struct{ *evm.Profile }

func (brokenReceipts) DecodeReceipts(json.RawMessage) ([]*model.Receipt, error) {
	panic("broken decoder")
}

// TestReceiptDecoderPanicIsAnError: receipts are decoded on their own
// goroutine while the block decodes; a panic there fails the read.
func TestReceiptDecoderPanicIsAnError(t *testing.T) {
	_, srv := fakeChain(t)
	src := rpc.New(dial(t, srv.URL()), brokenReceipts{evm.New("test")})
	_, _, err := src.BlockWithReceipts(context.Background(), 2)
	require.ErrorContains(t, err, "receipts of block 2")
	require.ErrorContains(t, err, "panic: broken decoder")
}
