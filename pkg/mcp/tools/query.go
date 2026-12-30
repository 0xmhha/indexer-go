package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/mcp"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// filterColumnState says whether every row holds the columns lists filter on.
type filterColumnState interface {
	FilterColumnsComplete(ctx context.Context) (bool, error)
}

// ColumnRef names a column of a table.
type ColumnRef struct {
	Table  ai.Code `json:"table"`
	Column ai.Code `json:"column"`
}

// ColumnInfo is one column of the rows of an answer.
type ColumnInfo struct {
	Table  ai.Code    `json:"table"`
	Column ai.Code    `json:"column"`
	Kind   ColumnKind `json:"kind"`
}

// Rows is one page of a structured query. A row holds one value per column, in
// the order of Columns. Truncated says that rows were left out of the page to
// keep the answer small; NextCursor continues after the last row shown.
// ReadAgain says that every row read was above Height: NextCursor is the
// request's own, none for a first page, and the same call reads them later.
type Rows struct {
	Head
	Columns    []ColumnInfo `json:"columns"`
	Rows       [][]ai.Cell  `json:"rows"`
	Returned   int          `json:"returned"`
	Truncated  bool         `json:"truncated"`
	NextCursor ai.Code      `json:"next_cursor,omitempty"`
	ReadAgain  bool         `json:"read_again,omitempty"`
	// Incomplete are the columns the query uses that older rows do not hold
	// yet: they read as null there, and a filter on one misses those rows.
	Incomplete []ColumnRef `json:"incomplete_columns,omitempty"`
}

// incomplete says whether older rows may lack the late columns. It is asked
// before the snapshot the rows are read in.
func (s *set) incomplete(ctx context.Context) (bool, error) {
	state, ok := s.store.(filterColumnState)
	if !ok {
		return false, nil
	}
	var complete bool
	if err := s.query(ctx, func(ctx context.Context) (err error) {
		complete, err = state.FilterColumnsComplete(ctx)
		return err
	}); err != nil {
		return false, fmt.Errorf("read the filter column state: %w", err)
	}
	return !complete, nil
}

// lateUsed lists the late columns among used, each once, in their order.
func lateUsed(used []query.Ref) []ColumnRef {
	seen := map[query.Ref]bool{}
	var out []ColumnRef
	for _, ref := range used {
		if lateColumns[ref] && !seen[ref] {
			seen[ref] = true
			out = append(out, ColumnRef{Table: ai.Code(ref.Table), Column: ai.Code(ref.Column)})
		}
	}
	return out
}

func cell(kind query.Kind, v port.RelationalValue) ai.Cell {
	switch {
	case v.Null:
		return ai.Cell{}
	case kind == query.KindBytes:
		return ai.BytesCell(v.Bytes)
	case kind == query.KindNumeric:
		return ai.NumberCell(v.Numeric)
	case kind == query.KindBool:
		return ai.BoolCell(v.Bool)
	}
	return ai.IntCell(v.Int)
}

// cursorAfter is the cursor of the page that follows row.
func cursorAfter(request queryRequest, row port.RelationalRow) (ai.Code, error) {
	keys := make([]query.Value, len(request.order))
	for i, place := range request.order {
		v := row[place]
		switch request.compiled.Keys[i].Kind {
		case query.KindBytes:
			keys[i] = query.Bytes(v.Bytes)
		case query.KindNumeric:
			keys[i] = query.Numeric(v.Numeric)
		case query.KindBool:
			keys[i] = query.Bool(v.Bool)
		default:
			keys[i] = query.Int(v.Int)
		}
	}
	next, err := request.compiled.Cursor(keys)
	if err != nil {
		return "", fmt.Errorf("make the cursor: %w", err)
	}
	return ai.Code(next), nil
}

// errTooWide is a query of which not one row fits an answer.
func errTooWide() error {
	return mcp.Invalid("a row does not fit the answer size; select fewer columns or raise mcp.max_answer_bytes")
}

// rows runs a checked query and returns as much of its page as fits.
func (s *set) rows(ctx context.Context, reader port.RelationalReader, request queryRequest) (Rows, error) {
	incomplete, err := s.incomplete(ctx)
	if err != nil {
		return Rows{}, err
	}
	var out Rows
	err = s.read(ctx, func(ctx context.Context, v view) error {
		out = Rows{Head: v.head, Columns: []ColumnInfo{}, Rows: [][]ai.Cell{}}
		for _, c := range request.compiled.Columns[:request.columns] {
			out.Columns = append(out.Columns, ColumnInfo{Table: ai.Code(c.Ref.Table), Column: ai.Code(c.Ref.Column), Kind: columnKinds[c.Kind]})
		}
		if incomplete {
			out.Incomplete = lateUsed(request.used)
		}
		if !v.indexed {
			return nil
		}
		var found []port.RelationalRow
		var next string
		err := s.query(ctx, func(ctx context.Context) (err error) {
			found, next, err = reader.QueryRows(ctx, request.spec)
			return err
		})
		switch {
		case errors.Is(err, port.ErrQueryTimeout):
			return fmt.Errorf("narrow the query, by a block range or an equality on an indexed column: %w", err)
		case err != nil:
			return fmt.Errorf("query the rows: %w", err)
		}

		// Without a snapshot a later block can be listed already.
		kept := found[:0:0]
		trailing := false
		for _, row := range found {
			trailing = request.block >= 0 && uint64(max(row[request.block].Int, 0)) > v.head.Height
			if !trailing {
				kept = append(kept, row)
			}
		}
		switch {
		case len(kept) == 0 && len(found) > 0 && !request.spec.OrderBy[0].Descending:
			// An ascending list has not passed these rows yet, so it does
			// not move past them. Newest first, they are behind it.
			next, out.ReadAgain = request.spec.After, true
		case trailing && len(kept) > 0 && next != "":
			// Rows left out at the end are read again by the next page.
			cursor, err := cursorAfter(request, kept[len(kept)-1])
			if err != nil {
				return err
			}
			next = string(cursor)
		}

		cells := make([][]ai.Cell, len(kept))
		for i, row := range kept {
			cells[i] = make([]ai.Cell, request.columns)
			for k, c := range request.compiled.Columns[:request.columns] {
				cells[i][k] = cell(c.Kind, row[k])
			}
		}
		whole := out
		page := func(k int) (Rows, error) {
			cut := whole
			cut.Found, cut.Rows, cut.Returned, cut.Truncated = k > 0, cells[:k], k, k < len(cells)
			cut.NextCursor = ai.Code(next)
			if k < len(cells) {
				cut.NextCursor = ""
				if k > 0 {
					var err error
					if cut.NextCursor, err = cursorAfter(request, kept[k-1]); err != nil {
						return Rows{}, err
					}
				}
			}
			return cut, nil
		}
		out, err = fitPage(s, len(cells), page)
		if err != nil {
			return err
		}
		if len(cells) > 0 && out.Returned == 0 {
			return errTooWide()
		}
		return nil
	})
	return out, err
}

// fitPage is fit for a page whose last form, with every row, can be shorter
// than the one before it, which has a cursor of its own.
func fitPage(s *set, n int, page func(k int) (Rows, error)) (Rows, error) {
	var failed error
	build := func(k int) Rows {
		out, err := page(k)
		if err != nil {
			failed = err
		}
		return out
	}
	whole := build(n)
	data, err := json.Marshal(whole)
	if err != nil {
		return Rows{}, fmt.Errorf("encode the answer: %w", err)
	}
	if len(data) <= s.budget {
		return whole, failed
	}
	out, err := fit(s, max(n-1, 0), build)
	if err != nil {
		return Rows{}, err
	}
	// The columns alone can be too long.
	if data, err = json.Marshal(out); err != nil {
		return Rows{}, fmt.Errorf("encode the answer: %w", err)
	}
	if len(data) > s.budget {
		return Rows{}, errTooWide()
	}
	return out, failed
}

func (s *set) queryTool(reader port.RelationalReader, arguments queryArguments) mcp.Tool {
	return tool{
		spec: mcp.ToolSpec{Name: "indexer_query_relational", Title: "Query the indexed tables",
			Description: "A page of rows of the indexed tables, described as columns, joins, filters and an order; " +
				"the resource indexer://schema/tables lists them. Follow next_cursor for more; " +
				"with read_again, only rows newer than height were read, so ask again later. " +
				"A query has 2 seconds: give a block range or an equality on an indexed column.",
			Input: arguments},
		run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			request, err := arguments.read(raw)
			if err != nil {
				return nil, err
			}
			return s.rows(ctx, reader, request)
		},
	}
}
