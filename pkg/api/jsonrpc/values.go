package jsonrpc

// How the methods that answer in the version 2 JSON form (pkg/core/model/jsonv2)
// read their parameters: exact kinds, hex quantities, whole hashes. The version
// 1 methods keep the looser readers existing clients rely on.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// The patterns of the values below, for the descriptions of the methods.
const (
	patternQuantity = `^0x(0|[1-9a-fA-F][0-9a-fA-F]*)$`
	patternBlockTag = `^(latest|earliest|0x(0|[1-9a-fA-F][0-9a-fA-F]*))$`
)

// hexPrefix begins every quantity, hash and address.
const hexPrefix = "0x"

// The names of blocks.
const (
	tagLatest    = "latest"
	tagEarliest  = "earliest"
	tagPending   = "pending"
	tagSafe      = "safe"
	tagFinalized = "finalized"
)

// nullResult answers "there is none". A nil result would leave "result" out
// of a version 1 response, which clients of the standard methods cannot read.
func nullResult() json.RawMessage { return json.RawMessage("null") }

// positional returns the elements of by-position params: at least required and
// at most len(names) of them. Absent and null params have none. A null element
// counts as absent, so that it is refused where a value is required and left
// out (nil) elsewhere.
func positional(params json.RawMessage, required int, names ...string) ([]json.RawMessage, *Error) {
	out := make([]json.RawMessage, len(names))
	value := bytes.Trim(params, jsonSpace)
	var given []json.RawMessage
	if len(value) > 0 && string(value) != "null" {
		if value[0] != '[' || json.Unmarshal(value, &given) != nil {
			return nil, invalidParams("params must be an array")
		}
	}
	if len(given) > len(names) {
		return nil, invalidParams(fmt.Sprintf("too many params: at most %d", len(names)))
	}
	for i, v := range given {
		if string(v) != "null" {
			out[i] = v
		}
	}
	for i := range required {
		if out[i] == nil {
			return nil, invalidParams("missing " + names[i])
		}
	}
	return out, nil
}

// noParams refuses values in the params of a method that takes none.
func noParams(params json.RawMessage) *Error {
	value := bytes.Trim(params, jsonSpace)
	if len(value) == 0 || string(value) == "null" || emptyContainer(value) {
		return nil
	}
	return invalidParams("the method takes no params")
}

// readString reads a JSON string.
func readString(raw json.RawMessage, name string) (string, *Error) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return "", invalidParams(name + " must be a string")
	}
	return s, nil
}

// readBool reads a boolean; absent is false.
func readBool(raw json.RawMessage, name string) (bool, *Error) {
	if raw == nil {
		return false, nil
	}
	var b bool
	if (raw[0] != 't' && raw[0] != 'f') || json.Unmarshal(raw, &b) != nil {
		return false, invalidParams(name + " must be a boolean")
	}
	return b, nil
}

// readQuantity reads a hex quantity: "0x0", or no zero after the prefix.
func readQuantity(raw json.RawMessage, name string) (uint64, *Error) {
	s, rpcErr := readString(raw, name)
	if rpcErr != nil {
		return 0, rpcErr
	}
	return parseQuantity(s, name)
}

func parseQuantity(s, name string) (uint64, *Error) {
	if strings.HasPrefix(s, hexPrefix) {
		n, err := hexutil.DecodeUint64(s)
		if err == nil {
			return n, nil
		}
		if errors.Is(err, hexutil.ErrUint64Range) {
			return 0, invalidParams(name + " is larger than 64 bits")
		}
	}
	return 0, invalidParams(name + ` must be a hex quantity such as "0x1a", without leading zeros`)
}

// readHash reads a string of 32 bytes in hex.
func readHash(raw json.RawMessage, name string) (common.Hash, *Error) {
	b, rpcErr := readBytes(raw, name, common.HashLength)
	return common.BytesToHash(b), rpcErr
}

// readAddress reads a string of 20 bytes in hex. The case of the letters is
// not checked.
func readAddress(raw json.RawMessage, name string) (common.Address, *Error) {
	b, rpcErr := readBytes(raw, name, common.AddressLength)
	return common.BytesToAddress(b), rpcErr
}

func readBytes(raw json.RawMessage, name string, size int) ([]byte, *Error) {
	s, rpcErr := readString(raw, name)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if len(s) == len(hexPrefix)+2*size && strings.HasPrefix(s, hexPrefix) {
		if b, err := hexutil.Decode(s); err == nil {
			return b, nil
		}
	}
	return nil, invalidParams(fmt.Sprintf("%s must be %d bytes in hex with 0x", name, size))
}

// blockRef names a block: the latest indexed one, or one by number.
type blockRef struct {
	latest bool
	number uint64
}

// readBlockRef reads a block number or tag. "earliest" is block 0, which is
// not stored when indexing began later. The indexer has no pending block, and
// what is safe or final is the node's to say.
func readBlockRef(raw json.RawMessage, name string) (blockRef, *Error) {
	s, rpcErr := readString(raw, name)
	if rpcErr != nil {
		return blockRef{}, rpcErr
	}
	switch s {
	case tagLatest:
		return blockRef{latest: true}, nil
	case tagEarliest:
		return blockRef{}, nil
	case tagPending, tagSafe, tagFinalized:
		return blockRef{}, invalidParams(fmt.Sprintf("%s %q is not supported: use %q, %q or a number", name, s, tagLatest, tagEarliest))
	}
	n, rpcErr := parseQuantity(s, name)
	return blockRef{number: n}, rpcErr
}
