package abi

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func arguments(t testing.TB, types ...string) abi.Arguments {
	t.Helper()
	args := make(abi.Arguments, len(types))
	for i, name := range types {
		var parts []abi.ArgumentMarshaling
		if strings.HasPrefix(name, "tuple") {
			parts = []abi.ArgumentMarshaling{{Name: "a", Type: "uint256"}, {Name: "b", Type: "string"}, {Name: "c", Type: "uint8[2]"}}
		}
		typ, err := abi.NewType(name, "", parts)
		require.NoError(t, err, name)
		args[i] = abi.Argument{Name: fmt.Sprintf("v%d", i), Type: typ}
	}
	return args
}

func words(values ...uint64) []byte {
	out := make([]byte, 0, len(values)*wordSize)
	for _, v := range values {
		var word [wordSize]byte
		binary.BigEndian.PutUint64(word[wordSize-8:], v)
		out = append(out, word[:]...)
	}
	return out
}

// TestUnpackRefusesWhatTheDataDoesNotHold: the size of an answer follows the
// data, not the numbers in the type or in the data.
func TestUnpackRefusesWhatTheDataDoesNotHold(t *testing.T) {
	// 20 levels of slices of two elements, both at the same place.
	shared := words(32)
	for range 20 {
		shared = append(shared, words(2, 64, 64)...)
	}
	shared = append(shared, words(0)...)

	tests := []struct {
		name string
		typ  string
		data []byte
	}{
		{"array beyond the address space", "uint256[576460752303423488]", words(1)},
		{"array longer than the data", "uint256[1000000000]", words(1, 2)},
		{"nested arrays", "uint8[4294967296][4294967296]", words(1)},
		{"slice of long arrays", "uint256[1073741824][]", words(32, 1, 7)},
		{"slice length", "uint256[]", words(32, 1<<62)},
		{"bytes length", "bytes", words(32, 1<<63)},
		{"offset", "string", words(^uint64(0), 0)},
		{"array of dynamic values", "string[1000000000]", words(32, 0)},
		{"elements at one place", "uint256" + strings.Repeat("[]", 21), shared},
		{"long value at one place", "bytes[]", append(append(words(32, 1000), bytes.Repeat(words(1000*32), 1000)...), append(words(32000), make([]byte, 32000)...)...)},
		{"no word", "uint256", []byte{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := arguments(t, tt.typ)
			_, err := Unpack(args, tt.data)
			assert.Error(t, err)
			assert.Error(t, UnpackIntoMap(args, map[string]interface{}{}, tt.data))
		})
	}
}

// tuple is the Go form of the test tuple.
type tuple struct {
	A *big.Int
	B string
	C [2]uint8
}

// TestUnpackReadsWhatWasPacked: every well-formed encoding is decoded as the
// abi package decodes it, large and deeply nested ones included.
func TestUnpackReadsWhatWasPacked(t *testing.T) {
	numbers := make([]*big.Int, 20000)
	for i := range numbers {
		numbers[i] = big.NewInt(int64(i))
	}
	texts := make([]string, 500)
	for i := range texts {
		texts[i] = strings.Repeat("x", i)
	}
	tup := tuple{A: big.NewInt(1), B: "b", C: [2]uint8{1, 2}}
	tests := []struct {
		types  []string
		values []interface{}
	}{
		{[]string{"uint256", "address", "bool"}, []interface{}{big.NewInt(1), common.Address{1}, true}},
		{[]string{"uint256[]"}, []interface{}{numbers}},
		{[]string{"string[]", "uint8"}, []interface{}{texts, uint8(1)}},
		{[]string{"bytes", "bytes"}, []interface{}{[]byte{}, bytes.Repeat([]byte{1}, 100000)}},
		{[]string{"uint8[2][3]", "uint8"}, []interface{}{[3][2]uint8{{1, 2}, {3, 4}, {5, 6}}, uint8(7)}},
		{[]string{"string[2][]", "string"}, []interface{}{[][2]string{{"a", "b"}, {"c", ""}}, "d"}},
		{[]string{"uint256[][][]"}, []interface{}{[][][]*big.Int{{}, {{}, {big.NewInt(1)}}}}},
		{[]string{"tuple", "tuple[]", "uint8"}, []interface{}{tup, []tuple{tup, tup}, uint8(1)}},
		{[]string{"uint256[0]", "uint8"}, []interface{}{[0]*big.Int{}, uint8(3)}},
		{[]string{"uint8[1][1][1][1][1][1]"}, []interface{}{[1][1][1][1][1][1]uint8{}}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.types, ","), func(t *testing.T) {
			args := arguments(t, tt.types...)
			data, err := args.Pack(tt.values...)
			require.NoError(t, err)
			want, err := args.Unpack(data)
			require.NoError(t, err)

			got, err := Unpack(args, data)
			require.NoError(t, err)
			assert.Equal(t, want, got)
			byName := map[string]interface{}{}
			require.NoError(t, UnpackIntoMap(args, byName, data))
			assert.Len(t, byName, len(want))
		})
	}
}

// TestUnpackEmptyAndIndexed: indexed arguments are not in the data.
func TestUnpackEmptyAndIndexed(t *testing.T) {
	args := arguments(t, "uint256[576460752303423488]", "uint8")
	args[0].Indexed = true
	got, err := Unpack(args, words(5))
	require.NoError(t, err)
	assert.Equal(t, []interface{}{uint8(5)}, got)

	got, err = Unpack(arguments(t, "uint256[576460752303423488][]"), words(32, 0))
	require.NoError(t, err, "no element, nothing to allocate")
	assert.Len(t, got, 1)

	_, err = Unpack(args, nil)
	assert.Error(t, err)
	got, err = Unpack(nil, nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// FuzzUnpack: whatever the abi package decodes from small data is decoded the
// same, unless the data reuses its words.
func FuzzUnpack(f *testing.F) {
	types := []string{
		"uint256", "string", "bytes", "uint8[]", "uint8[3]", "string[2]", "uint8[2][]", "uint256[][]",
		"tuple", "tuple[]", "tuple[2]", "bytes32[2][2]", "address[0]", "string[][2]",
	}
	f.Add(uint8(1), uint8(3), words(64, 96, 0, 1, 1))
	f.Add(uint8(7), uint8(8), words(64, 128, 1, 32, 1, 5, 1, 2, 3))
	f.Add(uint8(9), uint8(10), words(64, 64, 1, 32, 1, 128, 1, 2, 0))
	f.Fuzz(func(t *testing.T, a, b uint8, data []byte) {
		if len(data) > 1024 {
			return
		}
		args := arguments(t, types[int(a)%len(types)], types[int(b)%len(types)])
		got, err := Unpack(args, data)
		if err == errDataNotABI {
			return
		}
		want, wantErr := args.Unpack(data)
		require.Equal(t, wantErr == nil, err == nil, "%v %v", wantErr, err)
		require.Equal(t, want, got)
	})
}
