package feature_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/feature"
)

func TestArtifacts(t *testing.T) {
	key := feature.NewArtifactKey[[]int]("test.numbers")
	b := &feature.Block{}

	v, ok := feature.GetArtifact(b, key)
	assert.False(t, ok, "a new block holds nothing")
	assert.Nil(t, v)

	require.NoError(t, feature.PutArtifact(b, key, []int{1, 2}))
	v, ok = feature.GetArtifact(b, key)
	assert.True(t, ok)
	assert.Equal(t, []int{1, 2}, v)

	err := feature.PutArtifact(b, key, []int{3})
	assert.ErrorContains(t, err, `"test.numbers"`)
	v, _ = feature.GetArtifact(b, key)
	assert.Equal(t, []int{1, 2}, v, "a refused Put changes nothing")

	_, ok = feature.GetArtifact(&feature.Block{}, key)
	assert.False(t, ok, "artifacts belong to one block")
}

// "Put an empty value" differs from "nothing was put".
func TestArtifactsEmptyValueIsPut(t *testing.T) {
	b := &feature.Block{}
	empty := feature.NewArtifactKey[[]int]("test.empty")
	require.NoError(t, feature.PutArtifact(b, empty, nil))
	v, ok := feature.GetArtifact(b, empty)
	assert.True(t, ok)
	assert.Empty(t, v)

	none := feature.NewArtifactKey[error]("test.interface")
	require.NoError(t, feature.PutArtifact(b, none, nil))
	got, ok := feature.GetArtifact(b, none)
	assert.True(t, ok)
	assert.NoError(t, got)
}

// A key is its name and its type.
func TestArtifactKeyType(t *testing.T) {
	b := &feature.Block{}
	require.NoError(t, feature.PutArtifact(b, feature.NewArtifactKey[int]("test.same"), 1))
	_, ok := feature.GetArtifact(b, feature.NewArtifactKey[string]("test.same"))
	assert.False(t, ok)
	v, ok := feature.GetArtifact(b, feature.NewArtifactKey[int]("test.same"))
	assert.True(t, ok)
	assert.Equal(t, 1, v)
}
