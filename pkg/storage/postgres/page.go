package postgres

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// defaultPageLimit is the page size of lists asked for no limit.
const defaultPageLimit = 100

// A page cursor names its list and holds the sort key of the last item
// returned, so a list continues after it with a keyset query, and a cursor
// of one list is refused by another (port.Page).

// encodeCursor returns the cursor of list after the item with sort key
// parts.
func encodeCursor(list string, parts ...string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(list + "|" + strings.Join(parts, "|")))
}

// decodeCursor returns the n parts of a cursor of list, nil for an empty
// cursor.
func decodeCursor(list, cursor string, n int) ([]string, error) {
	if cursor == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return nil, port.ErrInvalidCursor
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != n+1 || parts[0] != list {
		return nil, port.ErrInvalidCursor
	}
	return parts[1:], nil
}

// pageLimit returns the rows a page reads: one more than it returns, to
// know whether a next page exists; 0 means no limit (defaultAll).
func pageLimit(page port.Page, defaultAll bool) int {
	switch {
	case page.Limit > 0:
		return page.Limit
	case defaultAll:
		return 0
	default:
		return defaultPageLimit
	}
}

// limitClause returns the LIMIT and OFFSET of a page read: limit+1 rows,
// after Offset rows unless the page continues after a cursor.
func limitClause(page port.Page, limit int, args *[]any) string {
	s := ""
	if page.After == "" && page.Offset > 0 {
		*args = append(*args, page.Offset)
		s += " OFFSET $" + itoa(len(*args))
	}
	if limit > 0 {
		// Read one extra row without overflowing for an unbounded int limit.
		n := uint64(limit) + 1
		if n > uint64(1<<63-1) {
			n = uint64(limit)
		}
		*args = append(*args, int64(n))
		s += " LIMIT $" + itoa(len(*args))
	}
	return s
}

// trimPage cuts rows to limit and reports whether a next page exists.
func trimPage[T any](rows []T, limit int) ([]T, bool) {
	if limit > 0 && len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}

// keyCol is one sort column of a list: its SQL expression, the type of its
// cursor value (kindInt, kindNumeric, kindBytes) and its direction. A column
// the select list also reads with a cast (balance::text) must be qualified
// with its table: ORDER BY resolves a bare name to the output column, which
// would sort the text.
type keyCol struct {
	expr string
	kind byte
	desc bool
}

const (
	kindInt     = 'i' // integer, cursor value in decimal
	kindNumeric = 'n' // numeric, cursor value in decimal
	kindBytes   = 'b' // bytea, cursor value in hex
)

// param returns the SQL of cursor value $n of the column's type.
func (k keyCol) param(n int) string {
	p := "$" + itoa(n)
	switch k.kind {
	case kindNumeric:
		return p + "::numeric"
	case kindBytes:
		return "decode(" + p + ", 'hex')"
	default:
		return p + "::bigint"
	}
}

// listQuery is a list read a page at a time with a keyset cursor.
type listQuery[T any] struct {
	list       string   // names the list in its cursors
	sql        string   // SELECT ... FROM ... WHERE <filter>
	args       []any    // arguments of sql
	keys       []keyCol // sort key, unique per item
	defaultAll bool     // Limit <= 0 returns every item
	scan       pgx.RowToFunc[T]
	keyOf      func(T) []string // the sort key of an item, as cursor values
}

// run reads one page: the items after the cursor (or after Offset items),
// in key order, and the cursor of the next page.
func (lq listQuery[T]) run(ctx context.Context, q querier, page port.Page) ([]T, string, error) {
	after, err := decodeCursor(lq.list, page.After, len(lq.keys))
	if err != nil {
		return nil, "", err
	}
	sql, args := lq.sql, append([]any{}, lq.args...)
	if after != nil {
		// (k1 > v1) OR (k1 = v1 AND k2 > v2) OR ..., with < for descending
		// columns.
		var or []string
		for i := range lq.keys {
			var and []string
			for j := 0; j <= i; j++ {
				k := lq.keys[j]
				args = append(args, after[j])
				op := "="
				if j == i {
					op = ">"
					if k.desc {
						op = "<"
					}
				}
				and = append(and, k.expr+" "+op+" "+k.param(len(args)))
			}
			or = append(or, "("+strings.Join(and, " AND ")+")")
		}
		sql += " AND (" + strings.Join(or, " OR ") + ")"
	}
	order := make([]string, len(lq.keys))
	for i, k := range lq.keys {
		order[i] = k.expr
		if k.desc {
			order[i] += " DESC"
		}
	}
	limit := pageLimit(page, lq.defaultAll)
	// Expressions and directions come only from package-owned keyCol
	// definitions. Cursor, filter and pagination values are always bound.
	sql += " ORDER BY " + strings.Join(order, ", ") + limitClause(page, limit, &args)
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, "", err
	}
	items, err := pgx.CollectRows(rows, lq.scan)
	if err != nil {
		return nil, "", err
	}
	items, more := trimPage(items, limit)
	if !more {
		return items, "", nil
	}
	return items, encodeCursor(lq.list, lq.keyOf(items[len(items)-1])...), nil
}

// cappedPage applies the limits the Pebble store gives the account
// abstraction lists: DefaultPaginationLimit items when the page asks for no
// limit, at most DefaultMaxPaginationLimit.
func cappedPage(page port.Page) port.Page {
	page.Limit = recentLimit(page.Limit)
	return page
}

// recentLimit bounds the limit of a "recent" read like cappedPage.
func recentLimit(limit int) int {
	if limit <= 0 {
		limit = constants.DefaultPaginationLimit
	}
	return min(limit, constants.DefaultMaxPaginationLimit)
}

// scanJSON reads a row of one column holding a port record as JSON.
func scanJSON[T any](row pgx.CollectableRow) (*T, error) {
	var data []byte
	if err := row.Scan(&data); err != nil {
		return nil, err
	}
	v := new(T)
	if err := json.Unmarshal(data, v); err != nil {
		return nil, err
	}
	return v, nil
}

// queryJSON reads the JSON records a query of one data column returns.
func queryJSON[T any](ctx context.Context, q querier, sql string, args ...any) ([]*T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanJSON[T])
}

// getJSON reads the one JSON record a query returns, port.ErrNotFound when
// there is none.
func getJSON[T any](ctx context.Context, q querier, sql string, args ...any) (*T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	v, err := pgx.CollectExactlyOneRow(rows, scanJSON[T])
	return v, notFound(err)
}
