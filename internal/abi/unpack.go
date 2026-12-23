package abi

import (
	"encoding/binary"
	"errors"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

const (
	wordSize = 32

	// An encoding holds each value once: a word of data belongs to one leaf
	// (a single value, or 32 bytes of a string) and the arrays and tuples
	// around it, at most maxNesting. Offsets can point to one place many
	// times, and a type can name an array longer than any data, so what
	// decoding may produce is bounded by the size of the data. A leaf costs
	// maxNesting and an array or a tuple 1, so that a word pays for its leaf
	// and all the nesting there can be, and no data pays for more than two
	// leaves a word.
	leafCost   = maxNesting
	wordBudget = 2 * maxNesting
	minBudget  = 1024
)

var (
	errDataTooShort = errors.New("abi: the data ends before its values")
	errDataNotABI   = errors.New("abi: the data holds fewer values than its type asks for")
)

// Unpack decodes the non-indexed arguments in data as abi.Arguments.Unpack
// does, for types and data that come from outside: it first checks that the
// data holds the values, and only then lets the abi package allocate them.
func Unpack(args abi.Arguments, data []byte) (values []interface{}, err error) {
	if err := checkData(args, data); err != nil {
		return nil, err
	}
	defer recoverUnpack(&err)
	return args.Unpack(data)
}

// UnpackIntoMap is Unpack storing the values in v by argument name.
func UnpackIntoMap(args abi.Arguments, v map[string]interface{}, data []byte) (err error) {
	if err := checkData(args, data); err != nil {
		return err
	}
	defer recoverUnpack(&err)
	return args.UnpackIntoMap(v, data)
}

// recoverUnpack turns a panic of the abi package, which builds Go types for
// the ABI's, into an error: some types have no Go type.
func recoverUnpack(err *error) {
	if recover() != nil {
		*err = errDataNotABI
	}
}

// checkData walks the values as the abi package reads them. Empty data is
// left to it.
func checkData(args abi.Arguments, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	w := &walker{left: budgetOf(data)}
	at := 0
	for _, arg := range args {
		if arg.Indexed {
			continue
		}
		size, err := w.value(arg.Type, data, at)
		if err != nil {
			return err
		}
		at += size
	}
	return nil
}

func budgetOf(data []byte) int { return len(data)/wordSize*wordBudget + minBudget }

// valueCost is what a value costs without the bytes of a string.
func valueCost(t abi.Type) int {
	switch t.T {
	case abi.SliceTy, abi.ArrayTy, abi.TupleTy:
		return 1
	}
	return leafCost
}

// walker pays for the values it passes.
type walker struct{ left int }

func (w *walker) spend(n int) error {
	if n > w.left {
		return errDataNotABI
	}
	w.left -= n
	return nil
}

// value checks one value whose head is at data[at:] and returns the size of
// the head: one word for a value stored elsewhere, else the value's size.
// Sizes are added up value by value, so none can overflow.
func (w *walker) value(t abi.Type, data []byte, at int) (int, error) {
	if err := w.spend(valueCost(t)); err != nil {
		return 0, err
	}
	if at+wordSize > len(data) {
		return 0, errDataTooShort
	}
	switch t.T {
	case abi.StringTy, abi.BytesTy, abi.SliceTy:
		body, length, err := lengthPrefixed(data, at)
		if err != nil {
			return 0, err
		}
		if t.T == abi.SliceTy {
			_, err = w.elements(t.Elem, length, body, 0)
		} else {
			err = w.spend(length / wordSize * leafCost)
		}
		return wordSize, err
	case abi.ArrayTy, abi.TupleTy:
		if !isDynamic(t) {
			return w.composite(t, data, at)
		}
		start, err := compositeStart(t.T, data, at)
		if err != nil {
			return 0, err
		}
		_, err = w.composite(t, data[start:], 0)
		return wordSize, err
	default:
		return wordSize, nil
	}
}

func (w *walker) composite(t abi.Type, data []byte, at int) (int, error) {
	if t.T == abi.ArrayTy {
		return w.elements(t.Elem, t.Size, data, at)
	}
	size := 0
	for i, elem := range t.TupleElems {
		if err := w.spend(len(t.TupleRawNames[i]) / wordSize); err != nil { // the output repeats it
			return 0, err
		}
		n, err := w.value(*elem, data, at+size)
		if err != nil {
			return 0, err
		}
		size += n
	}
	return size, nil
}

func (w *walker) elements(elem *abi.Type, count int, data []byte, at int) (int, error) {
	size := 0
	for range count {
		n, err := w.value(*elem, data, at+size)
		if err != nil {
			return 0, err
		}
		size += n
	}
	return size, nil
}

// lengthPrefixed returns the data after the length that the offset at
// data[at:] points to, and the length.
func lengthPrefixed(data []byte, at int) (body []byte, length int, err error) {
	start, err := wordAt(data, at, len(data)-wordSize)
	if err != nil {
		return nil, 0, err
	}
	body = data[start+wordSize:]
	length, err = wordAt(data, start, len(body))
	return body, length, err
}

// compositeStart reads the offset of a dynamic array or tuple. The abi
// package reads the last 8 bytes of an array's only.
func compositeStart(kind byte, data []byte, at int) (int, error) {
	if kind == abi.ArrayTy {
		return lowWordAt(data, at, len(data))
	}
	return wordAt(data, at, len(data))
}

// wordAt reads the word at data[at:] as a number of at most limit.
func wordAt(data []byte, at, limit int) (int, error) {
	for _, b := range data[at : at+wordSize-8] {
		if b != 0 {
			return 0, errDataTooShort
		}
	}
	return lowWordAt(data, at, limit)
}

// lowWordAt is wordAt for the last 8 bytes of the word, whatever the others.
func lowWordAt(data []byte, at, limit int) (int, error) {
	n := binary.BigEndian.Uint64(data[at+wordSize-8 : at+wordSize])
	if limit < 0 || n > uint64(limit) {
		return 0, errDataTooShort
	}
	return int(n), nil // #nosec G115 -- n <= limit, an int
}

// isDynamic reports whether a value of the type is stored apart from its head.
func isDynamic(t abi.Type) bool {
	switch t.T {
	case abi.StringTy, abi.BytesTy, abi.SliceTy:
		return true
	case abi.ArrayTy:
		return isDynamic(*t.Elem)
	case abi.TupleTy:
		for _, elem := range t.TupleElems {
			if isDynamic(*elem) {
				return true
			}
		}
	}
	return false
}
