package ai

import (
	"math/big"
	"strconv"

	"github.com/ethereum/go-ethereum/common/hexutil"
)

// maxExactInteger is the largest integer every JSON reader holds exactly.
const maxExactInteger = 1<<53 - 1

// Cell is one value of a row of a structured query: an integer, a decimal
// number, hex bytes, a boolean or null. It holds no text of the chain, since
// its constructors write digits and hex only. The zero value is null.
type Cell struct{ json string }

// IntCell is a number, or its decimal string when a JSON reader could round
// it.
func IntCell(v int64) Cell {
	text := strconv.FormatInt(v, 10)
	if v > maxExactInteger || v < -maxExactInteger {
		text = `"` + text + `"`
	}
	return Cell{json: text}
}

// NumberCell is the decimal string of v, null when v is nil.
func NumberCell(v *big.Int) Cell {
	if v == nil {
		return Cell{}
	}
	return Cell{json: `"` + v.String() + `"`}
}

// BytesCell is the 0x hex string of v.
func BytesCell(v []byte) Cell { return Cell{json: `"` + hexutil.Encode(v) + `"`} }

// BoolCell is true or false.
func BoolCell(v bool) Cell { return Cell{json: strconv.FormatBool(v)} }

// MarshalJSON writes the value.
func (c Cell) MarshalJSON() ([]byte, error) {
	if c.json == "" {
		return []byte("null"), nil
	}
	return []byte(c.json), nil
}
