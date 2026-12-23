package verifier

import (
	"cmp"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Bounds of the immutable values a record keeps. The submitted source decides
// how many there are, so a record must not grow with it without limit.
const (
	// maxImmutables caps the immutable variables of a record.
	maxImmutables = 256
	// maxImmutablePositions caps the positions of all of them together.
	maxImmutablePositions = 1024
	// maxImmutableIDLength caps the id the compiler gives a variable.
	maxImmutableIDLength = 64
)

// immutableValues reads the value of every immutable variable from hex encoded
// deployed code, without 0x, ordered by first position. It returns an empty
// list for an empty set of references, and nil when the values are not known or
// cannot all be recorded: no set at all (the compiler input did not select it,
// or the compiler has none, as before solc 0.6.5), over a bound, or a variable
// whose positions are not inside the code or do not hold one value. A shortened
// list would read as complete, so there is none.
func immutableValues(code string, refs map[string][]compiler.ImmutableReference) []port.ImmutableValue {
	if refs == nil || len(refs) > maxImmutables {
		return nil
	}
	codeLen := len(code) / hexCharsPerByte
	positions := 0
	values := make([]port.ImmutableValue, 0, len(refs))
	for id, idRefs := range refs {
		positions += len(idRefs)
		if len(id) > maxImmutableIDLength || len(idRefs) == 0 || positions > maxImmutablePositions {
			return nil
		}
		value := port.ImmutableValue{ID: id, Positions: make([]port.ImmutablePosition, len(idRefs))}
		for i, ref := range idRefs {
			// Immutables are value types, so none is longer than a word.
			if ref.Start < 0 || ref.Length <= 0 || ref.Length > common.HashLength || ref.Start > codeLen-ref.Length {
				return nil
			}
			read := "0x" + immutableValue(code, ref)
			if i > 0 && read != value.Value {
				return nil
			}
			value.Value = read
			value.Positions[i] = port.ImmutablePosition{Start: ref.Start, Length: ref.Length}
		}
		slices.SortFunc(value.Positions, func(a, b port.ImmutablePosition) int { return cmp.Compare(a.Start, b.Start) })
		values = append(values, value)
	}
	slices.SortFunc(values, func(a, b port.ImmutableValue) int {
		return cmp.Or(cmp.Compare(a.Positions[0].Start, b.Positions[0].Start), cmp.Compare(a.ID, b.ID))
	})
	return values
}
