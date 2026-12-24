package graphql

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/graphql-go/graphql/language/ast"
)

// Subscription documents are read with the parser, once per subscribe: the
// kind is a root field of the selected operation, so a name in a comment, a
// string, an alias or a nested field does not decide it.

// plainSubscription is what a connection without payloadFormat takes from a
// document. Such a connection keeps the documents the server has always
// served: the operation type is not enforced, and of several root fields one
// decides. The two flags report those cases.
type plainSubscription struct {
	kind              string // "" when the document asks for none
	notSubscription   bool
	severalRootFields bool
	unreadable        bool // the parser cannot read the document
}

// SubscriptionKind returns the subscription a document asks for as the
// WebSocket server reads it for a connection without options (by its root
// fields, without validating the document against the schema), "" when it
// serves none of them.
func SubscriptionKind(query string) string {
	read, err := readPlainSubscription(query, "")
	if err != nil {
		return ""
	}
	return read.kind
}

// readPlainSubscription reads the operation named operationName, or every
// operation when the name selects none.
func readPlainSubscription(query, operationName string) (read plainSubscription, err error) {
	parsed, err := parsePlain(query)
	if err != nil {
		// The server has always served such a document by the names in it.
		if kind := kindInText(withoutCommentsAndStrings(query)); kind != "" {
			return plainSubscription{kind: kind, unreadable: true}, nil
		}
		return plainSubscription{}, err
	}
	operations, fragments := definitionsOf(parsed.ast)
	if named := operationNamed(operations, operationName); named != nil {
		operations = []*ast.OperationDefinition{named}
	}
	walker := rootWalker{fragments: fragments, spread: map[string]bool{}}
	for _, op := range operations {
		read.notSubscription = read.notSubscription || op.Operation != ast.OperationTypeSubscription
		walker.walk(op.SelectionSet)
	}
	names := map[string]bool{}
	for _, f := range walker.fields {
		names[f.Name.Value] = true
	}
	read.severalRootFields = len(names) > 1
	read.kind = preferredKind(names)
	return read, nil
}

// nullLiteral finds a null where the document wants a value.
var nullLiteral = regexp.MustCompile(`[:\[,=]\s*(null)\b`)

// parsePlain parses a document. The parser has no null literal, so where it
// fails on a document with one, the nulls are read as numbers of the same
// length: the kind does not depend on a value.
func parsePlain(query string) (parsed *document, err error) {
	// This runs on a connection's goroutine, where nothing else recovers.
	defer func() {
		if v := recover(); v != nil {
			parsed, err = nil, fmt.Errorf("unreadable document: %v", v)
		}
	}()
	if parsed, err = parseDocument(query); err == nil {
		return parsed, nil
	}
	nulls := nullLiteral.FindAllStringSubmatchIndex(withoutCommentsAndStrings(query), -1)
	if len(nulls) == 0 {
		return nil, err
	}
	replaced := []byte(query)
	for _, m := range nulls {
		copy(replaced[m[2]:m[3]], "0   ")
	}
	return parseDocument(string(replaced))
}

// withoutCommentsAndStrings blanks the comments and strings of a document,
// keeping every other byte where it is. An unclosed string ends with its line,
// an unclosed block string with the document.
func withoutCommentsAndStrings(query string) string {
	const blockQuote = `"""`
	out := []byte(query)
	blank := func(from, to int) {
		for i := from; i < to; i++ {
			out[i] = ' '
		}
	}
	for i := 0; i < len(query); i++ {
		end := i
		switch {
		case query[i] == '#':
			for end < len(query) && query[end] != '\n' && query[end] != '\r' {
				end++
			}
		case strings.HasPrefix(query[i:], blockQuote):
			if n := strings.Index(query[i+len(blockQuote):], blockQuote); n >= 0 {
				end = i + 2*len(blockQuote) + n
			} else {
				end = len(query)
			}
		case query[i] == '"':
			for end = i + 1; end < len(query) && query[end] != '\n'; end++ {
				if query[end] == '\\' {
					end++
				} else if query[end] == '"' {
					end++
					break
				}
			}
			end = min(end, len(query))
		default:
			continue
		}
		blank(i, end)
		i = end - 1
	}
	return string(out)
}

// kindInText picks the kind among the names a text contains.
func kindInText(text string) string {
	names := map[string]bool{}
	for _, name := range registeredSubscriptionNames() {
		names[name] = strings.Contains(text, name)
	}
	for _, name := range builtinPrecedence {
		names[name] = strings.Contains(text, name)
	}
	maps.DeleteFunc(names, func(_ string, found bool) bool { return !found })
	return preferredKind(names)
}

// builtinPrecedence orders the built-in kinds for a document that selects
// several; registered ones come first.
var builtinPrecedence = [...]string{
	"newPendingTransactions", "reorg", "validatorSet", "chainConfig", "newBlock", "newTransaction", "logs",
}

// preferredKind picks the kind among the root field names: a registered
// subscription (the longest name, then the first in order), else the first
// built-in one of builtinPrecedence.
func preferredKind(names map[string]bool) string {
	best := ""
	for name := range names {
		if _, ok := registeredSubscription(name); !ok {
			continue
		}
		if len(name) > len(best) || len(name) == len(best) && name < best {
			best = name
		}
	}
	if best != "" {
		return best
	}
	if i := slices.IndexFunc(builtinPrecedence[:], func(name string) bool { return names[name] }); i >= 0 {
		return builtinPrecedence[i]
	}
	return ""
}

func definitionsOf(doc *ast.Document) ([]*ast.OperationDefinition, map[string]*ast.FragmentDefinition) {
	var operations []*ast.OperationDefinition
	fragments := map[string]*ast.FragmentDefinition{}
	for _, definition := range doc.Definitions {
		switch d := definition.(type) {
		case *ast.OperationDefinition:
			operations = append(operations, d)
		case *ast.FragmentDefinition:
			if d.Name != nil {
				fragments[d.Name.Value] = d
			}
		}
	}
	return operations, fragments
}

// operationNamed returns the operation called name, nil when name is empty or
// none is.
func operationNamed(operations []*ast.OperationDefinition, name string) *ast.OperationDefinition {
	if name == "" {
		return nil
	}
	for _, op := range operations {
		if op.Name != nil && op.Name.Value == name {
			return op
		}
	}
	return nil
}

// rootWalker collects the fields an operation selects at its root, through
// fragments and inline fragments. Each fragment is expanded once, so cycles
// end.
type rootWalker struct {
	fragments map[string]*ast.FragmentDefinition
	spread    map[string]bool
	fields    []*ast.Field
}

func (w *rootWalker) walk(set *ast.SelectionSet) {
	if set == nil {
		return
	}
	for _, selection := range set.Selections {
		switch s := selection.(type) {
		case *ast.Field:
			if s.Name != nil {
				w.fields = append(w.fields, s)
			}
		case *ast.InlineFragment:
			w.walk(s.SelectionSet)
		case *ast.FragmentSpread:
			if s.Name == nil || w.spread[s.Name.Value] {
				continue
			}
			w.spread[s.Name.Value] = true
			if fragment := w.fragments[s.Name.Value]; fragment != nil {
				w.walk(fragment.SelectionSet)
			}
		}
	}
}
