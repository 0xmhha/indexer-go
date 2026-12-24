package port

import "context"

// ColumnFillState says where the filling of the filter columns stands.
type ColumnFillState int

const (
	// ColumnFillNone: the database has nothing to fill, or this process may
	// not fill it. No write was made.
	ColumnFillNone ColumnFillState = iota
	// ColumnFillMore: the step filled its rows and more remain.
	ColumnFillMore
	// ColumnFillWaiting: a rollback could still restore rows without the
	// columns, so nothing is filled yet.
	ColumnFillWaiting
	// ColumnFillDone: this step filled the last rows.
	ColumnFillDone
	// ColumnFillIncomplete: every height has been visited and rows that
	// cannot be decoded were left without the columns.
	ColumnFillIncomplete
)

// ColumnFillStep is the outcome of one step of a ColumnFiller.
type ColumnFillStep struct {
	State ColumnFillState
	// Rows is how many rows the step filled.
	Rows int
	// Height is the highest height visited so far, End the highest height
	// to visit.
	Height, End uint64
	// Damaged is how many rows, over all steps, could not be decoded.
	Damaged uint64
}

// ColumnFiller is implemented by a store that may hold rows stored before
// the columns list filters compare. FillFilterColumns fills the rows of the
// next heights, about maxRows of each kind (a whole block at least), and
// records its progress with them. It must run on the single writer.
type ColumnFiller interface {
	FillFilterColumns(ctx context.Context, maxRows int) (ColumnFillStep, error)
}
