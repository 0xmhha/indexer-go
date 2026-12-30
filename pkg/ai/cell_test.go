package ai

import (
	"encoding/json"
	"math"
	"math/big"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A cell is digits, hex, a boolean or null, and no integer is rounded.
func TestCell(t *testing.T) {
	data, err := json.Marshal([]Cell{{}, IntCell(7), IntCell(1<<53 - 1), IntCell(1 << 53), IntCell(math.MinInt64),
		NumberCell(new(big.Int).Lsh(big.NewInt(1), 70)), NumberCell(nil), BytesCell([]byte{0xab}), BytesCell(nil), BoolCell(false)})
	require.NoError(t, err)
	assert.Equal(t, `[null,7,9007199254740991,"9007199254740992","-9223372036854775808",`+
		`"1180591620717411303424",null,"0xab","0x",false]`, string(data))
	assert.Empty(t, CheckAnswerType(reflect.TypeFor[[][]Cell]()))
}
