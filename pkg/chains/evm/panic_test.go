package evm

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/recovered"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// TestParallelDecodePanicIsAnError: a decoder that panics on one of the
// decoding goroutines of a large block fails that block.
func TestParallelDecodePanicIsAnError(t *testing.T) {
	p := New("test", WithTxDecoder(0, func(json.RawMessage) (*model.Transaction, error) { panic("broken decoder") }))
	raws := make([]json.RawMessage, 2*parallelDecodeMin)
	for i := range raws {
		raws[i] = json.RawMessage(`{}`)
	}
	_, err := p.decodeTxs(raws)
	var panicked *recovered.PanicError
	require.ErrorAs(t, err, &panicked)
	require.ErrorContains(t, err, "panic: broken decoder")
	require.NotEmpty(t, panicked.Stack)
}
