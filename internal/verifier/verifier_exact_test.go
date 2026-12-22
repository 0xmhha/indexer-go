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

		var cmp Comparison
		got, err := v.CompareBytecode(nearStr, base, "")
		require.NoError(t, err)
		assert.False(t, got, "CompareBytecode near match, variance=%v", allowVariance)

		cmp, err = v.CompareBytecodeWithImmutables(nearStr, appended(base, nil))
		require.NoError(t, err)
		assert.False(t, cmp.Match, "no refs near match, variance=%v", allowVariance)

		cmp, err = v.CompareBytecodeWithImmutables(nearStr, appended(base, refs))
		require.NoError(t, err)
		assert.False(t, cmp.Match, "refs near match, variance=%v", allowVariance)

		got, err = v.CompareBytecode(longer, base, "")
		require.NoError(t, err)
		assert.False(t, got, "different length, variance=%v", allowVariance)

		cmp, err = v.CompareBytecodeWithImmutables(longer, appended(base, refs))
		require.NoError(t, err)
		assert.False(t, cmp.Match, "different length with refs, variance=%v", allowVariance)
	}
}

// solcMetadata returns metadata as solc appends it: a CBOR map with an ipfs
// hash and the compiler version, then its 2-byte big-endian length.
func solcMetadata(hashByte string) string {
	return "a264697066735822" + strings.Repeat(hashByte, 34) + "64736f6c63430008140033"
}

// TestMetadataTailIsNotTrusted pins that only the CBOR blob the last two
// bytes describe is ignored: bytes appended after it, or a blob that is not
// solc metadata, make the deployed code differ.
func TestMetadataTailIsNotTrusted(t *testing.T) {
	code := "6080604052348015600e5780fd5b50"
	compiled := code + solcMetadata("bb")
	junk := strings.Repeat("ab", 500)

	tests := []struct {
		name     string
		deployed string
		want     bool
	}{
		{"other metadata hash", code + solcMetadata("aa"), true},
		{"500 bytes after the metadata", compiled + junk, false},
		{"500 bytes after a different metadata", code + solcMetadata("aa") + junk, false},
		{"length bytes point past the code", code + "a264697066735822" + strings.Repeat("aa", 34) + "64736f6c634300081400ff", false},
		{"length larger than the code", code + "ffff", false},
		{"junk shaped like a length", code + junk + "01f4", false},
		{"blob is not a cbor map", code + strings.Repeat("11", 6) + "0006", false},
	}
	for _, v := range []*ContractVerifier{
		{config: &Config{AllowMetadataVariance: true}},
		{config: &Config{AllowMetadataVariance: false}},
	} {
		for _, tt := range tests {
			got, err := v.CompareBytecodeWithImmutables(tt.deployed, appended(compiled, nil))
			require.NoError(t, err, tt.name)
			assert.Equal(t, tt.want, got.Match, "%s (variance=%v)", tt.name, v.config.AllowMetadataVariance)
		}
	}
}
