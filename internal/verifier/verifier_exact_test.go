package verifier

import (
	"strings"
	"testing"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCompareBytecodeRejectsNearMatch pins that a deployed bytecode differing
// from the compiled one in a few bytes is never reported as verified.
func TestCompareBytecodeRejectsNearMatch(t *testing.T) {
	const size = 200
	base := strings.Repeat("a", size)
	// 2% of the characters differ.
	near := []byte(base)
	for i := 0; i < size/50; i++ {
		near[i] = 'b'
	}
	nearStr := string(near)
	longer := base + strings.Repeat("a", 10)

	refs := map[string][]compiler.ImmutableReference{"1": {{Start: 90, Length: 2}}}

	for _, allowVariance := range []bool{true, false} {
		v := &ContractVerifier{config: &Config{AllowMetadataVariance: allowVariance}}

		got, err := v.CompareBytecode(nearStr, base, "")
		require.NoError(t, err)
		assert.False(t, got, "CompareBytecode near match, variance=%v", allowVariance)

		got, err = v.CompareBytecodeWithImmutables(nearStr, base, nil)
		require.NoError(t, err)
		assert.False(t, got, "no refs near match, variance=%v", allowVariance)

		got, err = v.CompareBytecodeWithImmutables(nearStr, base, refs)
		require.NoError(t, err)
		assert.False(t, got, "refs near match, variance=%v", allowVariance)

		got, err = v.CompareBytecode(longer, base, "")
		require.NoError(t, err)
		assert.False(t, got, "different length, variance=%v", allowVariance)

		got, err = v.CompareBytecodeWithImmutables(longer, base, refs)
		require.NoError(t, err)
		assert.False(t, got, "different length with refs, variance=%v", allowVariance)
	}
}
