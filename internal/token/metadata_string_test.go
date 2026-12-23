package token

import (
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDecodeStringLengthBeyondTheData: a string is cut at the end of the
// answer, whatever length the contract claims.
func TestDecodeStringLengthBeyondTheData(t *testing.T) {
	answer := func(length uint64) []byte {
		data := append(common.BigToHash(big.NewInt(32)).Bytes(), common.BigToHash(new(big.Int).SetUint64(length)).Bytes()...)
		return append(data, "text"...)
	}
	for _, tt := range []struct {
		length uint64
		want   string
	}{{0, ""}, {2, "te"}, {4, "text"}, {5, "text"}, {math.MaxInt64, "text"}, {math.MaxUint64 - 63, "text"}, {math.MaxUint64, "text"}} {
		got, err := new(MetadataFetcher).decodeString(answer(tt.length))
		require.NoError(t, err)
		assert.Equal(t, tt.want, got, "%d", tt.length)
	}
	_, err := new(MetadataFetcher).decodeString([]byte(strings.Repeat("\xff", 96)))
	assert.Error(t, err)
}
