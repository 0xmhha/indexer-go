package feature

import (
	"context"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

var testArtifact = NewArtifactKey[uint64]("test.number")

// handOver is a producer and a consumer of testArtifact in one pipeline.
// The consumer records what it was handed.
func handOver(seen *[]bool) *Pipeline {
	return &Pipeline{handlers: []namedHandler{
		{feature: "test.producer", h: BlockHandlerFunc(func(_ context.Context, b *Block) error {
			return PutArtifact(b, testArtifact, b.Model.Number)
		})},
		{feature: "test.consumer", h: BlockHandlerFunc(func(_ context.Context, b *Block) error {
			v, ok := GetArtifact(b, testArtifact)
			*seen = append(*seen, ok && v == b.Model.Number)
			return nil
		})},
	}}
}

func artifactBlock() *Block {
	return &Block{Model: &model.Block{Number: 7, Hash: common.Hash{7}}}
}

// Every run of the handlers starts without artifacts, so running a block
// again (the same value) hands over again.
func TestArtifactsLastOneRun(t *testing.T) {
	t.Run("pipeline", func(t *testing.T) {
		var seen []bool
		p, b := handOver(&seen), artifactBlock()
		require.NoError(t, p.HandleBlock(t.Context(), b))
		require.NoError(t, p.HandleBlock(t.Context(), b))
		assert.Equal(t, []bool{true, true}, seen)
	})
	t.Run("prepared", func(t *testing.T) {
		var seen []bool
		p, b := handOver(&seen), artifactBlock()
		prepared, err := p.PrepareBlock(t.Context(), b)
		require.NoError(t, err)
		require.NoError(t, prepared.HandleBlock(t.Context(), b))
		require.NoError(t, prepared.HandleBlock(t.Context(), b))
		assert.Equal(t, []bool{true, true}, seen)
	})
	// The writer units of one publication are one run.
	t.Run("writers", func(t *testing.T) {
		var seen []bool
		p, b := handOver(&seen), artifactBlock()
		plan, err := p.PrepareWriters(t.Context(), b, false, 1)
		require.NoError(t, err)
		checkpoint := func(context.Context, Unit) error { return nil }
		require.NoError(t, plan.Apply(t.Context(), b, checkpoint))
		require.NoError(t, plan.Apply(t.Context(), b, checkpoint))
		assert.Equal(t, []bool{true, true}, seen)
	})
}

type artifactPreparer struct{ BlockHandlerFunc }

func (artifactPreparer) PrepareBlock(_ context.Context, b *Block) (PreparedHandler, error) {
	return PreparedHandler{}, PutArtifact(b, testArtifact, 99)
}

// What a preparer puts into its block never reaches the handlers: they run
// later, in the writer, without it.
func TestArtifactsOfPreparationAreDropped(t *testing.T) {
	var handed bool
	p := &Pipeline{handlers: []namedHandler{{feature: "test.preparer", h: artifactPreparer{
		func(_ context.Context, b *Block) error {
			_, handed = GetArtifact(b, testArtifact)
			return nil
		}}}}}
	b := artifactBlock()
	prepared, err := p.PrepareBlock(t.Context(), b)
	require.NoError(t, err)
	require.NoError(t, prepared.HandleBlock(t.Context(), b))
	assert.False(t, handed)
}
