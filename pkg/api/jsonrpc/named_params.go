package jsonrpc

// How the by-name methods of version 2 read their params and write single
// values, for the methods of this package and of x/. The dispatcher has
// checked the member names against Spec.Params. A null member is the same as
// one left out.

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The pages of the lists of version 2.
const (
	defaultPageLimit = 20
	maxPageLimit     = 100
)

// The params of a page.
const (
	paramAfter = "after"
	paramLimit = "limit"
)

// badCursor is why an after is refused.
const badCursor = "after is not a cursor of this list"

// DecodeParams reads by-name params into req, a pointer to a struct whose
// fields are json.RawMessage, to be read with the functions below.
func DecodeParams(params json.RawMessage, req any) *Error {
	if err := json.Unmarshal(params, req); err != nil {
		return invalidParams("params are not readable")
	}
	return nil
}

// Given returns raw, or nil for a member that is left out or null.
func Given(raw json.RawMessage) json.RawMessage {
	if string(raw) == "null" {
		return nil
	}
	return raw
}

// requiredValue refuses a member that is left out.
func requiredValue[T any](raw json.RawMessage, name string,
	read func(json.RawMessage, string) (T, *Error)) (T, *Error) {
	if Given(raw) == nil {
		var zero T
		return zero, invalidParams("missing " + name)
	}
	return read(raw, name)
}

// ReadQuantity reads a required hex quantity.
func ReadQuantity(raw json.RawMessage, name string) (uint64, *Error) {
	return requiredValue(raw, name, readQuantity)
}

// ReadAddress reads a required address: 20 bytes in hex with 0x.
func ReadAddress(raw json.RawMessage, name string) (common.Address, *Error) {
	return requiredValue(raw, name, readAddress)
}

// ReadHash reads a required hash: 32 bytes in hex with 0x.
func ReadHash(raw json.RawMessage, name string) (common.Hash, *Error) {
	return requiredValue(raw, name, readHash)
}

// ReadBool reads a boolean; left out it is false.
func ReadBool(raw json.RawMessage, name string) (bool, *Error) {
	return readBool(Given(raw), name)
}

// ReadPage reads the limit and after of a list: a limit from 1 to 100, 20
// when left out, and a cursor that is not empty. A list refuses a cursor its
// store does not take with InvalidCursorError.
func ReadPage(after, limit json.RawMessage) (port.Page, *Error) {
	page := port.FirstPage(defaultPageLimit)
	if raw := Given(limit); raw != nil {
		n, err := strconv.Atoi(string(raw))
		if err != nil || n < 1 || n > maxPageLimit {
			return page, invalidParams(fmt.Sprintf("%s must be an integer from 1 to %d", paramLimit, maxPageLimit))
		}
		page.Limit = n
	}
	if raw := Given(after); raw != nil {
		cursor, rpcErr := readString(raw, paramAfter)
		if rpcErr != nil {
			return page, rpcErr
		}
		// The stores read "" as the first page, which no page answers with.
		if cursor == "" {
			return page, InvalidCursorError()
		}
		page.After = cursor
	}
	return page, nil
}

// InvalidCursorError refuses an after that is no cursor of the list.
func InvalidCursorError() *Error { return invalidParams(badCursor) }

// ReadSelector returns which of the exclusive selectors is given: values are
// theirs in the order of names. None or several are refused.
func ReadSelector(names []string, values ...json.RawMessage) (int, *Error) {
	given, count := 0, 0
	for i, raw := range values {
		if Given(raw) != nil {
			given, count = i, count+1
		}
	}
	if count != 1 {
		return 0, invalidParams(oneOf(names))
	}
	return given, nil
}

// oneOf says that exactly one of two or more names is to be given.
func oneOf(names []string) string {
	last := len(names) - 1
	return "exactly one of " + strings.Join(names[:last], ", ") + " and " + names[last]
}

// Quantity writes n as a hex quantity.
func Quantity(n uint64) string { return hexutil.EncodeUint64(n) }

// SignedQuantity writes n as a hex quantity, "-0x..." below zero. n must not
// be nil: an unknown value is not a number.
func SignedQuantity(n *big.Int) string { return hexutil.EncodeBig(n) }

// LowerAddress writes an address in lower case hex.
func LowerAddress(a common.Address) string { return hexutil.Encode(a[:]) }
