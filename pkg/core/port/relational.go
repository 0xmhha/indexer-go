package port

import (
	"context"
	"errors"
	"math/big"

	"github.com/0xmhha/indexer-go/pkg/query"
)

// RelationalReader reads lists described as structured queries over joined
// tables. It is optional: only a storage that keeps relational tables has it,
// and consumers take it by type assertion.
type RelationalReader interface {
	// QueryRows returns one page of the list spec describes and the cursor of
	// the next page, empty when there is none. A row holds the values of
	// spec.Select in their order; only published rows are read. It returns
	// ErrInvalidCursor for a spec.After the list did not return,
	// query.ErrInvalidSpec for a spec the store's catalog does not allow and
	// ErrQueryTimeout when the statement ran out of time. It must not be
	// called while a block transaction is bound to ctx (ErrInvalidData).
	QueryRows(ctx context.Context, spec query.Spec) (rows []RelationalRow, next string, err error)
}

// RelationalRow is one row, a value per selected column.
type RelationalRow []RelationalValue

// RelationalValue is one value of a row. The kind of its column in the catalog
// decides which field is set: Int for bigint and integer, Bytes, Numeric,
// Bool, or Text for text and JSON. With Null, none is.
type RelationalValue struct {
	Null    bool
	Int     int64
	Bytes   []byte
	Numeric *big.Int
	Bool    bool
	Text    string
}

// ErrQueryTimeout is returned for a read the storage ended because it ran
// longer than its time limit. The storage itself is healthy.
var ErrQueryTimeout = errors.New("storage: query timed out")
