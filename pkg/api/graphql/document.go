package graphql

import (
	"sort"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/graphql-go/graphql/language/location"
	"github.com/graphql-go/graphql/language/parser"
	"github.com/graphql-go/graphql/language/source"
)

// document is a parsed request. graphql-go finds the line and column of every
// error by scanning the request's text from its start, so an answer with many
// errors would cost the text's length for each of them. parseDocument
// therefore takes the text away from the parsed nodes (nothing else reads it
// after parsing), which leaves an error's offset in its location, and locate
// turns the offsets into lines and columns with one index of the text.
type document struct {
	ast        *ast.Document
	text       []byte
	lineStarts []int // offsets of the lines' first bytes, filled on first use
}

func parseDocument(text string) (*document, error) {
	src := source.NewSource(&source.Source{Body: []byte(text), Name: "GraphQL request"})
	doc, err := parser.Parse(parser.ParseParams{Source: src})
	if err != nil {
		return nil, err
	}
	body := src.Body
	src.Body = nil
	return &document{ast: doc, text: body}, nil
}

// locate gives the errors of the document's validation or execution the lines
// and columns graphql-go gives them when it holds the text. It is called once
// per result.
func (d *document) locate(result *graphql.Result) *graphql.Result {
	if result == nil {
		return nil
	}
	for i := range result.Errors {
		// The slice is shared with the original error, which is left alone.
		offsets := result.Errors[i].Locations
		if len(offsets) == 0 {
			continue
		}
		located := make([]location.SourceLocation, len(offsets))
		for j, at := range offsets {
			located[j] = d.position(at.Column - 1)
		}
		result.Errors[i].Locations = located
	}
	return result
}

// position is location.GetLocation: "\r\n", "\n" and "\r" end a line, and
// columns count bytes from 1.
func (d *document) position(offset int) location.SourceLocation {
	if d.lineStarts == nil {
		d.lineStarts = []int{0}
		for i, c := range d.text {
			if c == '\n' || c == '\r' && (i+1 == len(d.text) || d.text[i+1] != '\n') {
				d.lineStarts = append(d.lineStarts, i+1)
			}
		}
	}
	line := sort.Search(len(d.lineStarts), func(i int) bool { return d.lineStarts[i] > offset })
	return location.SourceLocation{Line: line, Column: offset - d.lineStarts[line-1] + 1}
}
