package graphql

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"

	"github.com/ethereum/go-ethereum/common"
)

// Resolvers read their address, hash and integer arguments with the helpers
// of this file. A refusal keeps the resolver's own message and says in its
// extensions which argument it refused. graphql-go keeps the extensions only
// when the resolver returns the error itself, so it must not be wrapped with
// fmt.Errorf; refuseWith adds context to one.
//
// The Lenient helpers accept what the current schema version has always
// accepted, malformed input included: tightening them breaks clients.

// codeInvalidArgument is extensions.code of a refused argument.
const codeInvalidArgument = "INVALID_ARGUMENT"

// argumentError refuses the argument named argument; a dot separates the
// field of an input object.
type argumentError struct {
	argument string
	err      error
}

// Error returns the refusal's message.
func (e argumentError) Error() string { return e.err.Error() }

// Unwrap returns the cause.
func (e argumentError) Unwrap() error { return e.err }

// Extensions implements gqlerrors.ExtendedError.
func (e argumentError) Extensions() map[string]interface{} {
	return map[string]interface{}{"code": codeInvalidArgument, "argument": e.argument}
}

// refuseArgument refuses argument with a message formatted like fmt.Errorf.
func refuseArgument(argument, format string, values ...any) error {
	return argumentError{argument: argument, err: fmt.Errorf(format, values...)}
}

// refuseWith prefixes context to err and keeps the argument err refused.
func refuseWith(context string, err error) error {
	var refused argumentError
	if !errors.As(err, &refused) {
		return fmt.Errorf("%s: %w", context, err)
	}
	return refuseArgument(refused.argument, "%s: %w", context, err)
}

// argRequired returns the argument name, refusing with refusal when it is
// missing or not a T.
func argRequired[T any](args map[string]interface{}, name, refusal string) (T, error) {
	value, ok := args[name].(T)
	if !ok {
		return value, refuseArgument(name, "%s", refusal)
	}
	return value, nil
}

// argNonEmpty is argRequired for a string that must not be empty.
func argNonEmpty(args map[string]interface{}, name, refusal string) (string, error) {
	value, _ := args[name].(string)
	if value == "" {
		return "", refuseArgument(name, "%s", refusal)
	}
	return value, nil
}

// argAddress returns the address argument name: 40 hex digits with or
// without 0x, in any case. It refuses with missing or malformed.
func argAddress(args map[string]interface{}, name, missing, malformed string) (common.Address, error) {
	value, err := argRequired[string](args, name, missing)
	if err != nil {
		return common.Address{}, err
	}
	if !common.IsHexAddress(value) {
		return common.Address{}, refuseArgument(name, "%s", malformed)
	}
	return common.HexToAddress(value), nil
}

// argAddressLenient reads any string as an address: it is cropped or padded
// to 20 bytes, and what follows the first character that is not hex is lost.
func argAddressLenient(value string) common.Address { return common.HexToAddress(value) }

// argHashLenient reads any string as a hash, like argAddressLenient with 32
// bytes.
func argHashLenient(value string) common.Hash { return common.HexToHash(value) }

// argUint parses the decimal value of argument. The refusal's message is
// refusal followed by the parse error.
func argUint(argument, value, refusal string) (uint64, error) {
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, refuseArgument(argument, "%s: %w", refusal, err)
	}
	return n, nil
}

// argUintLenient is argUint for a value that is ignored when it is not a
// number.
func argUintLenient(value string) (uint64, bool) {
	n, err := strconv.ParseUint(value, 10, 64)
	return n, err == nil
}

// argBigInt parses the decimal value of argument, which may have a sign.
func argBigInt(argument, value, refusal string) (*big.Int, error) {
	n, ok := argBigIntLenient(value)
	if !ok {
		return nil, refuseArgument(argument, "%s", refusal)
	}
	return n, nil
}

// argBigIntLenient is argBigInt for a value that is ignored when it is not a
// number.
func argBigIntLenient(value string) (*big.Int, bool) {
	return new(big.Int).SetString(value, 10)
}
