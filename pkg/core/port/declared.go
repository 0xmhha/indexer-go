package port

import (
	"context"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/query"
)

// Declared tables of version 2 are database tables with one column per event
// argument (refactoring plan R6-1). A table is named after its declaration;
// the storage creates it when it opens.

// DeclaredTablePrefix begins the name of the database table of every declared
// table.
const DeclaredTablePrefix = "declared_"

// DeclaredRow is one log stored in a declared table, identified by its table
// and log position.
type DeclaredRow struct {
	Table       string
	BlockNumber uint64
	BlockTime   uint64 // Unix seconds
	TxHash      common.Hash
	LogIndex    uint
	Address     common.Address
	// Fields are the columns of the event's arguments.
	Fields []DeclaredField
}

// DeclaredField is the value of one column; Kind decides which field of
// Value is set.
type DeclaredField struct {
	Column string
	Kind   query.Kind
	Value  RelationalValue
}

// DeclaredFilter is one condition on a column of a declared table.
type DeclaredFilter struct {
	Column string
	Op     query.Operator
	Values []query.Value
}

// DeclaredQuery describes one page of a declared table's rows. Rows are in
// the order of OrderBy, then of their log position, all ascending or all
// descending.
type DeclaredQuery struct {
	Table   string
	Filters []DeclaredFilter
	// OrderBy names at most two columns of bounded size.
	OrderBy    []string
	Descending bool
	// After is the cursor of the previous page, empty for the first.
	After string
	Limit int
}

// DeclaredTableStore writes and reads declared tables of version 2. It is
// optional: only a storage that keeps relational tables has it.
type DeclaredTableStore interface {
	// SaveDeclaredRow stores a row; a row already stored at the same log
	// position is kept as it is.
	SaveDeclaredRow(ctx context.Context, row *DeclaredRow) error
	// ResetDeclaredTable removes a table's rows and creates it again as the
	// storage was opened with it, in the transaction bound to ctx.
	ResetDeclaredTable(ctx context.Context, table string) error
	// ListDeclaredRows returns one page of rows and the cursor of the next
	// page, with the errors of RelationalReader.QueryRows.
	ListDeclaredRows(ctx context.Context, q DeclaredQuery) (rows []*DeclaredRow, next string, err error)
}
