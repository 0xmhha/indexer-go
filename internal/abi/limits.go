package abi

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

// Limits of ABI text. Parsing costs grow faster than the text with the
// nesting of a type and with names used many times; contracts stay far below.
const (
	maxABIText   = 1 << 20
	maxTypeText  = 256
	maxNameText  = 256
	maxNesting   = 16 // arrays and tuples around a value
	maxSameNames = 128
)

var (
	errABITooLong    = fmt.Errorf("the ABI is longer than %d bytes", maxABIText)
	errTypeTooDeep   = fmt.Errorf("a type nests more than %d arrays and tuples", maxNesting)
	errTypeTooLong   = fmt.Errorf("a type is longer than %d bytes", maxTypeText)
	errNameTooLong   = fmt.Errorf("a name is longer than %d bytes", maxNameText)
	errSameNames     = fmt.Errorf("a name is used more than %d times", maxSameNames)
	errEmptyArray    = errors.New("an array type has length 0")
	errArrayBrackets = errors.New("an array type has misplaced brackets")
)

// emptyArray matches an array type of length 0. Solidity has none, and a
// value of one costs nothing in the data.
var emptyArray = regexp.MustCompile(`\[0+\]`)

// Parse parses ABI JSON that comes from outside as abi.JSON does, within the
// limits of this package.
func Parse(text string) (abi.ABI, error) {
	if len(text) > maxABIText {
		return abi.ABI{}, errABITooLong
	}
	// Every argument is checked where it is read, also one that a repeated
	// key replaces: abi.JSON builds the types of all of them.
	var entries []struct {
		Type, Name      string
		Inputs, Outputs []checkedArgument
	}
	if err := json.NewDecoder(strings.NewReader(text)).Decode(&entries); err != nil {
		return abi.ABI{}, err
	}
	names := map[[2]string]int{}
	for _, e := range entries {
		key := [2]string{e.Type, e.Name}
		if names[key]++; names[key] > maxSameNames {
			return abi.ABI{}, errSameNames
		}
	}
	return abi.JSON(strings.NewReader(text))
}

// NewType is abi.NewType for a type without components, within the limits of
// this package.
func NewType(text string) (abi.Type, error) {
	if err := checkArgument(abi.ArgumentMarshaling{Type: text}, 0); err != nil {
		return abi.Type{}, err
	}
	return abi.NewType(text, "", nil)
}

type checkedArgument struct{}

// UnmarshalJSON checks an argument and keeps nothing.
func (*checkedArgument) UnmarshalJSON(data []byte) error {
	var arg abi.ArgumentMarshaling
	if err := json.Unmarshal(data, &arg); err != nil {
		return err
	}
	return checkArgument(arg, 0)
}

// checkArgument checks an argument inside depth arrays and tuples.
func checkArgument(arg abi.ArgumentMarshaling, depth int) error {
	if len(arg.Type) > maxTypeText {
		return errTypeTooLong
	}
	if len(arg.Name) > maxNameText {
		return errNameTooLong
	}
	if emptyArray.MatchString(arg.Type) {
		return errEmptyArray
	}
	depth += strings.Count(arg.Type, "[")
	if len(arg.Components) > 0 {
		depth++
	}
	if depth > maxNesting {
		return errTypeTooDeep
	}
	names := make(map[string]int, len(arg.Components))
	for _, c := range arg.Components {
		name := abi.ToCamelCase(c.Name)
		if names[name]++; names[name] > maxSameNames {
			return errSameNames
		}
		if err := checkArgument(c, depth); err != nil {
			return err
		}
	}
	return nil
}
