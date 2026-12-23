package abi

import (
	"encoding/json"
	"fmt"
	"math/big"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const tupleComponents = `,"components":[{"name":"a","type":"uint256"},{"name":"b_c","type":"string"},{"name":"_d","type":"uint8[2]"},` +
	`{"name":"e","type":"tuple[]","components":[{"name":"f","type":"bytes32"},{"name":"g","type":"uint8[]"}]}]`

// methodABI is an ABI whose method "get" returns the types.
func methodABI(types ...string) string {
	outputs := make([]string, len(types))
	for i, typ := range types {
		components := ""
		if strings.HasPrefix(typ, "tuple") {
			components = tupleComponents
		}
		outputs[i] = fmt.Sprintf(`{"name":"v%d","type":%q%s}`, i, typ, components)
	}
	return `[{"type":"function","name":"get","inputs":[],"outputs":[` + strings.Join(outputs, ",") + `]}]`
}

func asJSON(t *testing.T, v interface{}) string {
	t.Helper()
	out, err := json.Marshal(v)
	require.NoError(t, err)
	return string(out)
}

// sameAsABIPackage compares a Call's outputs with the abi package's.
func sameAsABIPackage(t *testing.T, text string, data []byte) {
	t.Helper()
	parsed, err := Parse(text)
	require.NoError(t, err)
	call, err := FindCall(text, "get")
	require.NoError(t, err)
	want, wantErr := parsed.Methods["get"].Outputs.UnpackValues(data)
	got, gotErr := call.Unpack(data)
	if gotErr == errDataNotABI && wantErr == nil {
		return // reuses its words
	}
	require.Equal(t, wantErr == nil, gotErr == nil, "%v, %v", wantErr, gotErr)
	if wantErr == nil {
		require.Equal(t, asJSON(t, want), asJSON(t, got))
	}
}

type inner struct {
	F [32]byte
	G []uint8
}

type outer struct {
	A *big.Int
	B string   `abi:"b_c"`
	D [2]uint8 `abi:"_d"`
	E []inner
}

// TestCallAnswersTheJSONOfTheABIPackage for well-formed encodings.
func TestCallAnswersTheJSONOfTheABIPackage(t *testing.T) {
	numbers := make([]*big.Int, 5000)
	for i := range numbers {
		numbers[i] = big.NewInt(int64(-i))
	}
	tup := outer{A: big.NewInt(1), B: `"<é`, D: [2]uint8{1, 2}, E: []inner{{F: [32]byte{1}, G: []uint8{1, 2}}, {}}}
	tests := []struct {
		types  []string
		values []interface{}
	}{
		{[]string{"uint256", "address", "bool", "int8"}, []interface{}{big.NewInt(1), common.Address{0xab}, true, int8(-1)}},
		{[]string{"int256[]", "uint64"}, []interface{}{numbers, uint64(1 << 63)}},
		{[]string{"bytes", "string", "bytes4", "function"}, []interface{}{[]byte{1}, "x", [4]byte{1}, [24]byte{2}}},
		{[]string{"uint8[]", "uint8[32]", "bytes32[2]", "bytes[]"}, []interface{}{[]uint8{1, 2}, [32]uint8{3}, [2][32]byte{{4}}, [][]byte{{5}, {}}}},
		{[]string{"address[2][]", "bool"}, []interface{}{[][2]common.Address{{{1}, {2}}}, false}},
		{[]string{"string[2][]", "string[][2]"}, []interface{}{[][2]string{{"a", "b"}}, [2][]string{{}, {"c"}}}},
		{[]string{"tuple", "tuple[]", "tuple[2]", "uint8"}, []interface{}{tup, []outer{tup}, [2]outer{tup, tup}, uint8(1)}},
		{[]string{"uint8" + strings.Repeat("[1]", 8) + "[]"}, []interface{}{make([][1][1][1][1][1][1][1][1]uint8, 2000)}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.types, ","), func(t *testing.T) {
			text := methodABI(tt.types...)
			parsed, err := abi.JSON(strings.NewReader(text))
			require.NoError(t, err)
			data, err := parsed.Methods["get"].Outputs.Pack(tt.values...)
			require.NoError(t, err)
			call, err := FindCall(text, "get")
			require.NoError(t, err)
			_, err = call.Unpack(data)
			require.NoError(t, err)
			sameAsABIPackage(t, text, data)
			_, err = Unpack(parsed.Methods["get"].Outputs, data)
			require.NoError(t, err)
		})
	}
}

// TestFindCallMethods: names, overloads and selectors follow the abi package.
func TestFindCallMethods(t *testing.T) {
	text := `[{"type":"constructor","inputs":[]},{"type":"event","name":"f","inputs":[]},
		{"type":"function","name":"f","inputs":[]},
		{"type":"function","name":"f","inputs":[{"name":"","type":"uint256"},{"name":"s","type":"string"}]},
		{"type":"function","name":"f0","inputs":[{"name":"b","type":"bytes32[3][]"},{"name":"t","type":"tuple","components":[{"name":"a","type":"bool"},{"name":"c","type":"tuple[]","components":[{"name":"d","type":"address"}]}]}]}]`
	parsed, err := abi.JSON(strings.NewReader(text))
	require.NoError(t, err)
	require.Len(t, parsed.Methods, 3)
	for name, m := range parsed.Methods {
		call, err := FindCall(text, name)
		require.NoError(t, err, name)
		assert.Equal(t, m.ID, call.id, name)
		assert.Len(t, call.Inputs, len(m.Inputs))
	}
	_, err = FindCall(text, "g")
	assert.ErrorIs(t, err, ErrNoMethod)

	call, err := FindCall(text, "f0")
	require.NoError(t, err)
	want, err := parsed.Pack("f0", big.NewInt(7), "text")
	require.NoError(t, err)
	got, err := call.Pack([]interface{}{big.NewInt(7), "text"})
	require.NoError(t, err)
	assert.Equal(t, want, got)
	_, err = call.Pack(nil)
	assert.Error(t, err)

	call, err = FindCall(text, "f00")
	require.NoError(t, err)
	_, err = call.Pack([]interface{}{nil, nil})
	assert.ErrorIs(t, err, errCompositeInput)
}

// refusedABIs are ABIs beyond the limits, as text of one method "get".
var refusedABIs = map[string]string{
	"text":          strings.Repeat(" ", maxABIText+1),
	"nesting":       methodABI("uint8" + strings.Repeat("[]", maxNesting+1)),
	"type":          methodABI("uint256[" + strings.Repeat("1", maxTypeText) + "]"),
	"tuple nesting": `[{"type":"function","name":"get","outputs":[` + strings.Repeat(`{"name":"a","type":"tuple","components":[`, maxNesting+1) + `{"name":"a","type":"bool"}` + strings.Repeat(`]}`, maxNesting+1) + `]}]`,
	"name":          `[{"type":"function","name":"get","outputs":[{"type":"tuple","components":[{"type":"bool","name":"` + strings.Repeat("a", maxNameText+1) + `"}]}]}]`,
	"same methods":  "[" + strings.Repeat(`{"type":"function","name":"f"},`, maxSameNames+1) + `{"type":"function","name":"get"}]`,
	"replaced":      `[{"type":"function","name":"get","outputs":[{"type":"bool` + strings.Repeat("[]", maxNesting+1) + `","name":""}],"outputs":[{"name":"","type":"bool"}]}]`,
}

func TestABIsBeyondTheLimits(t *testing.T) {
	for name, text := range refusedABIs {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(text)
			assert.Error(t, err)
			if name != "replaced" { // FindCall reads the value that counts only
				_, err = FindCall(text, "get")
				assert.Error(t, err)
			}
		})
	}
	_, err := NewType("uint8" + strings.Repeat("[]", maxNesting+1))
	assert.ErrorIs(t, err, errTypeTooDeep)
	typ, err := NewType("uint8" + strings.Repeat("[]", maxNesting))
	require.NoError(t, err)
	assert.EqualValues(t, abi.SliceTy, typ.T)
}

// TestLimitsAreExact: what is at a limit is accepted.
func TestLimitsAreExact(t *testing.T) {
	fields := func(n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = `{"name":"a","type":"bool"}`
		}
		return `[{"type":"error","name":"e","inputs":[{"name":"t","type":"tuple","components":[` + strings.Join(parts, ",") + `]}]}]`
	}
	functions := func(n int) string {
		return "[" + strings.TrimSuffix(strings.Repeat(`{"type":"function","name":"f"},`, n), ",") + "]"
	}
	for _, tt := range []struct {
		at, over string
		want     error
	}{
		{strings.Repeat(" ", maxABIText-2) + "[]", strings.Repeat(" ", maxABIText-1) + "[]", errABITooLong},
		{fields(maxSameNames), fields(maxSameNames + 1), errSameNames},
		{functions(maxSameNames), functions(maxSameNames + 1), errSameNames},
	} {
		_, err := Parse(tt.at)
		assert.NoError(t, err)
		_, err = Parse(tt.over)
		assert.ErrorIs(t, err, tt.want)
	}
	array := func(n int) string { return "uint8[" + strings.Repeat("1", n-len("uint8[]")) + "]" }
	_, err := NewType(array(maxTypeText))
	assert.NotErrorIs(t, err, errTypeTooLong)
	_, err = NewType(array(maxTypeText + 1))
	assert.ErrorIs(t, err, errTypeTooLong)
	_, err = NewType("uint8[00]")
	assert.ErrorIs(t, err, errEmptyArray)
}

func TestFindCallRefusesTypes(t *testing.T) {
	for _, typ := range []string{"uint8[0]", "uint8[-1]", "uint8[x]", "uint8]", "uint8[", "uint8[1]x", "nothing", "", "uint8[99999999999999999999]", " tuple"} {
		_, err := FindCall(`[{"type":"function","name":"get","outputs":[{"name":"","type":"`+typ+`"}]}]`, "get")
		assert.Error(t, err, typ)
	}
	for _, components := range []string{``, `{"name":"","type":"bool"}`, `{"name":"1a","type":"bool"}`, `{"name":"a,b","type":"bool"}`,
		`{"name":"a","type":"bool"},{"name":"a","type":"bool"}`} {
		_, err := FindCall(`[{"type":"function","name":"get","outputs":[{"name":"","type":"tuple","components":[`+components+`]}]}]`, "get")
		assert.Error(t, err, components)
	}
	_, err := FindCall(`{`, "get")
	assert.Error(t, err)
}

// TestCallCostFollowsTheData: over types and data chosen to be expensive,
// decoding and its JSON stay within a fixed multiple of the input, and
// nothing remains afterwards.
func TestCallCostFollowsTheData(t *testing.T) {
	const size = 1 << 17 // bytes of data
	filled := func(head ...uint64) []byte {
		data := make([]byte, size)
		copy(data, words(head...))
		return data
	}
	longName := strings.Repeat("a", maxNameText)
	tests := []struct {
		name string
		text string
		data []byte
	}{
		{"nested static arrays", methodABI(fmt.Sprintf("bytes32[%d]", size/wordSize) + strings.Repeat("[1]", maxNesting-1)), filled()},
		{"many empty slices", methodABI("uint8[][]"), filled(32, size/wordSize-2)},
		{"long names", `[{"type":"function","name":"get","outputs":[{"name":"","type":"tuple[]","components":[{"name":"` + longName + `","type":"uint8"}]}]}]`, filled(32, size/wordSize-2)},
		{"long arrays", methodABI("uint256[4294967296][4294967296]", "uint8[9223372036854775807][]"), filled(32, 1<<11)},
		{"numbers", methodABI("uint256[]"), filled(32, size/wordSize-2)},
		{"one string many times", nestedTuples("string[]"), inTuples("string[]", sharedStrings(size))},
		{"a long string of control characters", nestedTuples("string"), inTuples("string", append(words(32, size), make([]byte, size)...))},
		{"one string many times, flat", methodABI("string[]"), sharedStrings(size)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			call, err := FindCall(tt.text, "get")
			require.NoError(t, err)
			var out []byte
			if values, err := call.Unpack(tt.data); err == nil {
				out, err = json.Marshal(values)
				require.NoError(t, err)
			}
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			allocated := after.TotalAlloc - before.TotalAlloc
			t.Logf("allocated %d (%d times the data), JSON %d, %v", allocated, allocated/size, len(out), elapsed)
			assert.Less(t, allocated, uint64(200*size))
			assert.Less(t, elapsed, 5*time.Second)
		})
	}
}

// nestedTuples returns the type inside as many tuples as there may be.
func nestedTuples(typ string) string {
	n := maxNesting - strings.Count(typ, "[")
	return `[{"type":"function","name":"get","outputs":[` + strings.Repeat(`{"name":"a","type":"tuple","components":[`, n) +
		`{"name":"a","type":"` + typ + `"}` + strings.Repeat(`]}`, n) + `]}]`
}

// inTuples is the data of nestedTuples(typ) when data is that of typ: every
// tuple follows its offset.
func inTuples(typ string, data []byte) []byte {
	var out []byte
	for range maxNesting - strings.Count(typ, "[") {
		out = append(out, words(32)...)
	}
	return append(out, data...)
}

// sharedStrings is the data of a string[] whose strings are all one string.
func sharedStrings(size int) []byte {
	data := make([]byte, size)
	count := size / wordSize / 3
	copy(data, words(32, uint64(count)))
	for i := range count {
		copy(data[(2+i)*wordSize:], words(uint64((count+1)*wordSize)))
	}
	copy(data[(count+3)*wordSize:], words(uint64(size/2)))
	return data
}

// TestCallRefusesOneStringManyTimes: the bytes of strings count.
func TestCallRefusesOneStringManyTimes(t *testing.T) {
	call, err := FindCall(methodABI("string", "string", "string", "string"), "get")
	require.NoError(t, err)
	data := append(words(128, 128, 128, 128, 4096), make([]byte, 4096)...)
	_, err = call.Unpack(data)
	assert.ErrorIs(t, err, errDataNotABI)
	args := abi.Arguments{}
	for range 4 {
		typ, err := NewType("string")
		require.NoError(t, err)
		args = append(args, abi.Argument{Type: typ})
	}
	_, err = Unpack(args, data)
	assert.ErrorIs(t, err, errDataNotABI)
}

// TestCallRefusesOneArrayManyTimes: each value costs what a word pays for.
func TestCallRefusesOneArrayManyTimes(t *testing.T) {
	const arrays, elements = 100, 40
	data := words(32, arrays)
	for range arrays {
		data = append(data, words(arrays*wordSize)...)
	}
	data = append(data, words(elements)...)
	data = append(data, make([]byte, elements*wordSize)...)
	call, err := FindCall(methodABI("bytes32[][]"), "get")
	require.NoError(t, err)
	_, err = call.Unpack(data)
	assert.ErrorIs(t, err, errDataNotABI)
	typ, err := NewType("bytes32[][]")
	require.NoError(t, err)
	_, err = Unpack(abi.Arguments{{Type: typ}}, data)
	assert.ErrorIs(t, err, errDataNotABI)
}

// TestCallCountsFieldNames: the output repeats the names, also those of a
// tuple that many offsets share.
func TestCallCountsFieldNames(t *testing.T) {
	const fields, count = 8, 1000
	data := words(32, count)
	for range count { // the tuple after the offsets
		data = append(data, words(count*wordSize)...)
	}
	for range fields { // an empty slice each
		data = append(data, words(fields*wordSize)...)
	}
	data = append(data, words(0)...)
	for _, length := range []int{1, maxNameText - 1} {
		components := make([]string, fields)
		for i := range components {
			components[i] = fmt.Sprintf(`{"name":"%s%d","type":"uint8[]"}`, strings.Repeat("a", length), i)
		}
		text := `[{"type":"function","name":"get","outputs":[{"name":"","type":"tuple[]","components":[` + strings.Join(components, ",") + `]}]}]`
		call, err := FindCall(text, "get")
		require.NoError(t, err)
		_, err = call.Unpack(data)
		parsed, parseErr := Parse(text)
		require.NoError(t, parseErr)
		_, checkErr := Unpack(parsed.Methods["get"].Outputs, data)
		if length == 1 {
			require.NoError(t, err)
			require.NoError(t, checkErr)
			continue
		}
		assert.ErrorIs(t, err, errDataNotABI)
		assert.ErrorIs(t, checkErr, errDataNotABI)
	}
}

func TestCallAnswerLimit(t *testing.T) {
	call, err := FindCall(methodABI("uint256"), "get")
	require.NoError(t, err)
	_, err = call.Unpack(make([]byte, maxAnswer))
	require.NoError(t, err)
	_, err = call.Unpack(make([]byte, maxAnswer+wordSize))
	assert.ErrorIs(t, err, errAnswerTooLong)
}

// TestCallRefusesAPaddedFunction: the bytes after a function are zero.
func TestCallRefusesAPaddedFunction(t *testing.T) {
	call, err := FindCall(methodABI("function"), "get")
	require.NoError(t, err)
	_, err = call.Unpack(words(1))
	assert.ErrorIs(t, err, errDataNotABI)
}

// FuzzCall: any data is decoded as the abi package decodes it.
func FuzzCall(f *testing.F) {
	types := []string{
		"uint256", "string", "bytes", "uint8[]", "uint8[3]", "string[2]", "uint8[2][]", "uint256[][]", "tuple", "tuple[]",
		"tuple[2]", "bytes32[2][2]", "string[][2]", "bool", "function", "int16", "bytes3", "address[]",
	}
	f.Add(uint8(1), uint8(3), words(64, 96, 0, 1, 1))
	f.Add(uint8(9), uint8(10), words(64, 64, 1, 32, 1, 128, 1, 2, 0))
	f.Add(uint8(8), uint8(13), words(64, 1, 1, 160, 2, 3, 224, 1, 1, 1, 32, 7, 64, 1, 1))
	f.Fuzz(func(t *testing.T, a, b uint8, data []byte) {
		if len(data) > 1024 {
			return
		}
		sameAsABIPackage(t, methodABI(types[int(a)%len(types)], types[int(b)%len(types)]), data)
	})
}

// FuzzFindCall: no text panics, and what is accepted has the abi package's
// selector.
func FuzzFindCall(f *testing.F) {
	f.Add(methodABI("tuple", "uint8[2][]"))
	f.Add(`[{"type":"function","name":"get","inputs":[{"type":"uint8[]"}]}]`)
	for _, name := range []string{"tuple nesting", "replaced"} {
		f.Add(refusedABIs[name])
	}
	f.Fuzz(func(t *testing.T, text string) {
		call, err := FindCall(text, "get")
		if err != nil {
			return
		}
		func() {
			defer func() { _ = recover() }() // the abi package's own
			if parsed, err := Parse(text); err == nil {
				assert.Equal(t, parsed.Methods["get"].ID, call.id)
			}
		}()
	})
}
