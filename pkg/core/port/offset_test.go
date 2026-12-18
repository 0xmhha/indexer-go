package port

import (
	"errors"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPort_CheckOffset(t *testing.T) {
	tests := []struct {
		name    string
		offset  int64
		max     int
		tooMany bool
	}{
		{"zero", 0, 10000, false},
		{"below", 9999, 10000, false},
		{"at the cap", 10000, 10000, false},
		{"one above", 10001, 10000, true},
		{"far above", 2_000_000_000, 10000, true},
		{"beyond int32", math.MaxInt64, 10000, true},
		{"negative is not a deep page", -5, 10000, false},
		{"cap off", 2_000_000_000, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckOffset(tt.offset, tt.max)
			if !tt.tooMany {
				require.NoError(t, err)
				return
			}
			var tooLarge *OffsetTooLargeError
			require.True(t, errors.As(err, &tooLarge), "want OffsetTooLargeError, got %v", err)
			assert.Equal(t, tt.offset, tooLarge.Offset)
			assert.Equal(t, tt.max, tooLarge.Max)
			assert.Contains(t, err.Error(), "after")
		})
	}
}

func TestPort_OffsetOverflow(t *testing.T) {
	require.NoError(t, OffsetOverflow("99999999999999999999", 0), "no cap")

	err := OffsetOverflow("99999999999999999999", 10000)
	var tooLarge *OffsetTooLargeError
	require.True(t, errors.As(err, &tooLarge))
	assert.Contains(t, err.Error(), "99999999999999999999")
	assert.NotContains(t, err.Error(), "9223372036854775807")
	assert.Equal(t, "99999999999999999999", tooLarge.Given())

	err = CheckOffset(10001, 10000)
	require.True(t, errors.As(err, &tooLarge))
	assert.EqualValues(t, 10001, tooLarge.Given())
}
