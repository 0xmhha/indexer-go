package wbft

// Positions of the elements every layout shares.
const (
	indexRound         = 5
	indexPreparedSeal  = 6
	indexCommittedSeal = 7
	indexGasTip        = 8 // only in layouts with a gas tip
)

// Layout describes the element list of a chain's WBFT extra data. The zero
// value is the Standard layout. Layouts are constants, so no package can change
// the hash rules another profile relies on.
type Layout uint8

const (
	// Standard is the go-wbft layout without a gas tip (9 elements).
	Standard Layout = iota
	// StableNet is the go-stablenet layout with a gas tip (10 elements).
	StableNet
)

// HasGasTip reports whether the list carries the Anzeon gas tip before the
// epoch info.
func (l Layout) HasGasTip() bool { return l == StableNet }

// Elements returns the number of elements in the list.
func (l Layout) Elements() int {
	if l.HasGasTip() {
		return 10
	}
	return 9
}

// epochInfoIndex is the position of the epoch info, the last element.
func (l Layout) epochInfoIndex() int { return l.Elements() - 1 }
