package abi

import (
	"encoding/binary"
	"errors"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

const (
	wordSize = 32

	// An encoding holds each value once: the values of a type are at most a
	// few per word of data (a tuple or an array counts besides its fields).
	// Offsets can point to one place many times, and a type can name an array
	// longer than any data, so what decoding may produce is bounded by the
	// size of the data.
	valuesPerWord = 8
	minValues     = 1024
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
	w := &walker{left: len(data)/wordSize*valuesPerWord + minValues}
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

// walker counts the values it passes.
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
	if err := w.spend(1); err != nil {
		return 0, err
	}
	if at+wordSize > len(data) {
		return 0, errDataTooShort
	}
	switch t.T {
	case abi.StringTy, abi.BytesTy, abi.SliceTy:
		start, err := wordAt(data, at, len(data)-wordSize)
		if err != nil {
			return 0, err
		}
		body := data[start+wordSize:]
		length, err := wordAt(data, start, len(body))
		if err != nil {
			return 0, err
		}
		if t.T == abi.SliceTy {
			_, err = w.elements(t.Elem, length, body, 0)
		} else {
			err = w.spend(length / wordSize)
		}
		return wordSize, err
	case abi.ArrayTy, abi.TupleTy:
		if !isDynamic(t) {
			return w.composite(t, data, at)
		}
		// The abi package reads the last 8 bytes of an array's offset only.
		read := wordAt
		if t.T == abi.ArrayTy {
			read = lowWordAt
		}
		start, err := read(data, at, len(data))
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
	for _, elem := range t.TupleElems {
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
