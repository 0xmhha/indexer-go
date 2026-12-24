package abi

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// ErrNoMethod is returned by FindCall when the ABI has no such method.
var ErrNoMethod = errors.New("the ABI has no such method")

// maxAnswer is the longest answer Unpack decodes. It is far above what a
// contract can usefully return; callers still have the raw answer.
const maxAnswer = 1 << 20

var (
	errCompositeInput = errors.New("array and tuple parameters are not supported")
	errAnswerTooLong  = fmt.Errorf("the answer is longer than %d bytes", maxAnswer)
)

// Call is one method of an ABI a request supplies. The abi package makes a Go
// type of every array and tuple type, and Go keeps such types until the
// process ends, so a Call reads the types itself and decodes into slices and
// ordered objects. Their JSON is that of the abi package's values.
type Call struct {
	Inputs  []Param
	Outputs []Param
	id      []byte
}

// Param is a parameter or a result, or a field of a tuple.
type Param struct {
	Name string
	Type *ParamType
}

// ParamType is the type of a Param.
type ParamType struct {
	// Leaf is the type of a single value; its T is SliceTy, ArrayTy or
	// TupleTy, and nothing else is set, for the other types.
	Leaf abi.Type

	elem      *ParamType // of a slice or an array
	length    int        // of an array
	fields    []Param    // of a tuple
	signature string
	dynamic   bool
}

// FindCall returns a method of ABI JSON. Overloaded methods have the names
// the abi package gives them: f, f0, f1 in the order of the ABI.
func FindCall(text, method string) (*Call, error) {
	if len(text) > maxABIText {
		return nil, errABITooLong
	}
	var entries []struct {
		Type, Name      string
		Inputs, Outputs json.RawMessage
	}
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&entries); err != nil {
		return nil, err
	}
	used := map[string]bool{}
	same := map[string]int{}
	for _, e := range entries {
		if e.Type != "function" {
			continue
		}
		if same[e.Name]++; same[e.Name] > maxSameNames {
			return nil, errSameNames
		}
		name := abi.ResolveNameConflict(e.Name, func(s string) bool { return used[s] })
		used[name] = true
		if name != method {
			continue
		}
		inputs, err := readParams(e.Inputs)
		if err != nil {
			return nil, err
		}
		outputs, err := readParams(e.Outputs)
		if err != nil {
			return nil, err
		}
		id := crypto.Keccak256([]byte(e.Name + signatureOf(inputs)))[:4]
		return &Call{Inputs: inputs, Outputs: outputs, id: id}, nil
	}
	return nil, ErrNoMethod
}

func readParams(raw json.RawMessage) ([]Param, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var args []abi.ArgumentMarshaling
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	params := make([]Param, len(args))
	for i, arg := range args {
		if err := checkArgument(arg, 0); err != nil {
			return nil, err
		}
		typ, err := newParamType(arg.Type, arg)
		if err != nil {
			return nil, err
		}
		params[i] = Param{Name: arg.Name, Type: typ}
	}
	return params, nil
}

func signatureOf(params []Param) string {
	types := make([]string, len(params))
	for i, p := range params {
		types[i] = p.Type.signature
	}
	return "(" + strings.Join(types, ",") + ")"
}

// newParamType reads text, arg's type or an array type without its last
// brackets.
func newParamType(text string, arg abi.ArgumentMarshaling) (*ParamType, error) {
	if open := strings.LastIndexByte(text, '['); open >= 0 {
		if !strings.HasSuffix(text, "]") {
			return nil, errArrayBrackets
		}
		elem, err := newParamType(text[:open], arg)
		if err != nil {
			return nil, err
		}
		t := &ParamType{elem: elem, signature: elem.signature + text[open:]}
		size := text[open+1 : len(text)-1]
		if size == "" {
			t.Leaf.T, t.dynamic = abi.SliceTy, true
			return t, nil
		}
		length, err := strconv.ParseUint(size, 10, 63)
		if err != nil {
			return nil, errArrayBrackets
		}
		if length == 0 {
			return nil, errEmptyArray
		}
		t.Leaf.T, t.length, t.dynamic = abi.ArrayTy, int(length), elem.dynamic // #nosec G115 -- 63 bits
		return t, nil
	}
	if text == "tuple" {
		return newTupleType(arg.Components)
	}
	leaf, err := abi.NewType(text, arg.InternalType, nil)
	if err != nil {
		return nil, err
	}
	if leaf.T == abi.TupleTy {
		return nil, fmt.Errorf("unsupported type %q", text)
	}
	return &ParamType{
		Leaf:      leaf,
		signature: leaf.String(),
		dynamic:   leaf.T == abi.StringTy || leaf.T == abi.BytesTy,
	}, nil
}

func newTupleType(components []abi.ArgumentMarshaling) (*ParamType, error) {
	if len(components) == 0 {
		return nil, errors.New("a tuple type has no fields")
	}
	t := &ParamType{Leaf: abi.Type{T: abi.TupleTy}, fields: make([]Param, len(components))}
	names := make(map[string]bool, len(components))
	for i, c := range components {
		if !isIdentifier(c.Name) || names[c.Name] {
			return nil, fmt.Errorf("tuple field %d has an invalid or repeated name", i)
		}
		names[c.Name] = true
		typ, err := newParamType(c.Type, c)
		if err != nil {
			return nil, err
		}
		t.fields[i] = Param{Name: c.Name, Type: typ}
		t.dynamic = t.dynamic || typ.dynamic
	}
	t.signature = signatureOf(t.fields)
	return t, nil
}

func isIdentifier(name string) bool {
	for i, c := range name {
		if c != '_' && !unicode.IsLetter(c) && (i == 0 || !unicode.IsDigit(c)) {
			return false
		}
	}
	return name != ""
}

// Pack encodes a call with one value of the abi package's Go type for each
// input.
func (c *Call) Pack(values []interface{}) ([]byte, error) {
	args := make(abi.Arguments, len(c.Inputs))
	for i, in := range c.Inputs {
		switch in.Type.Leaf.T {
		case abi.SliceTy, abi.ArrayTy, abi.TupleTy:
			return nil, errCompositeInput
		}
		args[i] = abi.Argument{Name: in.Name, Type: in.Type.Leaf}
	}
	data, err := args.Pack(values...)
	if err != nil {
		return nil, err
	}
	return append(bytes.Clone(c.id), data...), nil
}

// Unpack decodes the outputs from an answer.
func (c *Call) Unpack(data []byte) ([]interface{}, error) {
	if len(data) > maxAnswer {
		return nil, errAnswerTooLong
	}
	r := &reader{walker{left: budgetOf(data)}}
	values := make([]interface{}, len(c.Outputs))
	at := 0
	for i, out := range c.Outputs {
		v, size, err := r.value(out.Type, data, at)
		if err != nil {
			return nil, err
		}
		values[i] = v
		at += size
	}
	return values, nil
}

// reader decodes values as the abi package reads them, counting them as it
// goes. Nothing is allocated for a value before its data is read.
type reader struct{ walker }

// value returns the value whose head is at data[at:] and the head's size.
func (r *reader) value(t *ParamType, data []byte, at int) (interface{}, int, error) {
	if err := r.spend(valueCost(t.Leaf)); err != nil {
		return nil, 0, err
	}
	if at+wordSize > len(data) {
		return nil, 0, errDataTooShort
	}
	switch t.Leaf.T {
	case abi.StringTy, abi.BytesTy, abi.SliceTy:
		body, length, err := lengthPrefixed(data, at)
		if err != nil {
			return nil, 0, err
		}
		if t.Leaf.T == abi.SliceTy {
			v, _, err := r.elements(t.elem, length, body, 0)
			return bytesOf(t.elem, v), wordSize, err
		}
		if err := r.spend(length / wordSize * leafCost); err != nil {
			return nil, 0, err
		}
		if t.Leaf.T == abi.StringTy {
			return string(body[:length]), wordSize, nil
		}
		return bytes.Clone(body[:length]), wordSize, nil
	case abi.ArrayTy, abi.TupleTy:
		if !t.dynamic {
			return r.composite(t, data, at)
		}
		start, err := compositeStart(t.Leaf.T, data, at)
		if err != nil {
			return nil, 0, err
		}
		v, _, err := r.composite(t, data[start:], 0)
		return v, wordSize, err
	default:
		v, err := leafValue(t.Leaf, data[at:at+wordSize])
		return v, wordSize, err
	}
}

func (r *reader) composite(t *ParamType, data []byte, at int) (interface{}, int, error) {
	if t.Leaf.T == abi.ArrayTy {
		v, size, err := r.elements(t.elem, t.length, data, at)
		if b, ok := bytesOf(t.elem, v).([]byte); ok && len(b) == wordSize {
			return [wordSize]byte(b), size, err // callers print it as they print a bytes32
		}
		return v, size, err
	}
	out := object{fields: t.fields, values: make([]interface{}, 0, min(len(t.fields), len(data)/wordSize))}
	size := 0
	for _, f := range t.fields {
		if err := r.spend(len(f.Name) / wordSize); err != nil { // the JSON repeats it
			return nil, 0, err
		}
		v, n, err := r.value(f.Type, data, at+size)
		if err != nil {
			return nil, 0, err
		}
		out.values = append(out.values, v)
		size += n
	}
	return out, size, nil
}

func (r *reader) elements(elem *ParamType, count int, data []byte, at int) ([]interface{}, int, error) {
	values, size := []interface{}{}, 0
	for range count {
		v, n, err := r.value(elem, data, at+size)
		if err != nil {
			return nil, 0, err
		}
		values = append(values, v)
		size += n
	}
	return values, size, nil
}

// bytesOf returns a slice of uint8 as bytes, which the abi package makes of it.
func bytesOf(elem *ParamType, values []interface{}) interface{} {
	if elem.Leaf.T != abi.UintTy || elem.Leaf.Size != 8 {
		return values
	}
	out := make([]byte, len(values))
	for i, v := range values {
		out[i], _ = v.(uint8)
	}
	return out
}

func leafValue(t abi.Type, word []byte) (interface{}, error) {
	switch t.T {
	case abi.IntTy, abi.UintTy:
		return abi.ReadInteger(t, word)
	case abi.BoolTy:
		n, err := wordAt(word, 0, 1)
		if err != nil {
			return nil, errDataNotABI
		}
		return n == 1, nil
	case abi.AddressTy:
		return common.BytesToAddress(word), nil
	case abi.FixedBytesTy:
		return abi.ReadFixedBytes(t, word)
	case abi.FunctionTy:
		if binary.BigEndian.Uint64(word[24:]) != 0 {
			return nil, errDataNotABI
		}
		return [24]byte(word[:24]), nil
	default:
		return nil, fmt.Errorf("unsupported type %s", t.String())
	}
}

// object is a decoded tuple; its JSON keeps the order of the fields.
type object struct {
	fields []Param
	values []interface{}
}

// MarshalJSON implements json.Marshaler. It writes the tuples inside itself,
// since encoding/json copies what each Marshaler returns.
func (o object) MarshalJSON() ([]byte, error) { return appendJSON(nil, o) }

func appendJSON(out []byte, value interface{}) ([]byte, error) {
	var err error
	switch v := value.(type) {
	case object:
		out = append(out, '{')
		for i, field := range v.values {
			if i > 0 {
				out = append(out, ',')
			}
			if out, err = appendJSON(out, v.fields[i].Name); err != nil {
				return nil, err
			}
			if out, err = appendJSON(append(out, ':'), field); err != nil {
				return nil, err
			}
		}
		return append(out, '}'), nil
	case []interface{}:
		out = append(out, '[')
		for i, elem := range v {
			if i > 0 {
				out = append(out, ',')
			}
			if out, err = appendJSON(out, elem); err != nil {
				return nil, err
			}
		}
		return append(out, ']'), nil
	default:
		leaf, err := json.Marshal(v)
		return append(out, leaf...), err
	}
}
