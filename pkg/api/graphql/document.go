package graphql

import (
	"slices"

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
	ast     *ast.Document
	text    []byte
	breaks  []int // offsets of the line breaks, filled on first use
	indexed bool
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

// position is location.GetLocation for every offset: "\r\n", "\n" and "\r" end
// a line, columns count bytes from 1, and an offset inside "\r\n" is column 0
// of the next line (the lexer gives some nodes such offsets after non-ASCII
// comments).
func (d *document) position(offset int) location.SourceLocation {
	if !d.indexed {
		d.indexed = true
		for i, c := range d.text {
			if c == '\r' || c == '\n' && (i == 0 || d.text[i-1] != '\r') {
				d.breaks = append(d.breaks, i)
			}
		}
	}
	passed, _ := slices.BinarySearch(d.breaks, offset) // breaks before offset
	if passed == 0 {
		return location.SourceLocation{Line: 1, Column: offset + 1}
	}
	start := d.breaks[passed-1] + 1
	if d.text[start-1] == '\r' && start < len(d.text) && d.text[start] == '\n' {
		start++
	}
	return location.SourceLocation{Line: passed + 1, Column: offset - start + 1}
}
