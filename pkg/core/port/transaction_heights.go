package port

import "context"

// TransactionHeightReader tells which heights of a block range can hold a
// transaction of a type, so that a list filtered by type need not read every
// block of the range. It is optional: a store without it has the whole range
// read.
type TransactionHeightReader interface {
	// HeightsWithTransactionType returns the heights from from on that hold a
	// transaction of type txType: distinct, ascending, in [from, through].
	// Every other height in [from, through] holds none. Heights after
	// through, which is at most to, are unknown; a store may stop early on a
	// page or time limit or on a later failure and return what it has up to
	// through.
	//
	// ok is false when nothing is known about any height, whatever the
	// reason; heights and through then mean nothing and the range is read as
	// without this port. The store logs its own failures.
	//
	// The answer only tells which blocks to read: the blocks decide what
	// matches, so a height that holds none may be listed.
	HeightsWithTransactionType(ctx context.Context, txType int, from, to uint64) (heights []uint64, through uint64, ok bool)
}
