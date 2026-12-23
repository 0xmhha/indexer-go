package graphql

import (
	"encoding/json"
	"math"
	"strconv"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/ast"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// offsetArgument is the name of the argument and input field that skip
// items of a list: pagination.offset, reorgs(offset:), the notification
// filters' offset. The resolvers read it in several places (the shared
// pagination parser, the token lists, the chain extensions), so the cap is
// checked once on the request document instead.
const offsetArgument = "offset"

// checkDocumentOffset returns the error of the first offset in doc above
// max, or nil. It reads literal values, variables (with the defaults of
// their definitions) and, for variables holding objects, any "offset" key
// in them (pagination: $p). Every fragment definition is read once per
// operation, without expanding spreads, so a fragment cannot hide an offset
// and a fragment bomb costs nothing here.
func checkDocumentOffset(doc *ast.Document, variables *requestVariables, max int) error {
	if max <= 0 {
		return nil
	}
	var fragments []*ast.FragmentDefinition
	for _, def := range doc.Definitions {
		if f, ok := def.(*ast.FragmentDefinition); ok {
			fragments = append(fragments, f)
		}
	}
	w := offsetWalker{visit: func(n int64, overflow string) error {
		if overflow != "" {
			return port.OffsetOverflow(overflow, max)
		}
		return port.CheckOffset(n, max)
	}}
	// Every operation sees the values the request gives, so the objects among
	// them are checked once, then each operation's own defaults.
	given := false
	for _, def := range doc.Definitions {
		op, ok := def.(*ast.OperationDefinition)
		if !ok {
			continue
		}
		w.vars = variables.operation(op)
		if !given {
			given = true
			for name, v := range variables.given {
				if isContainer(v) {
					if err := w.variable(name, true); err != nil {
						return err
					}
				}
			}
		}
		for name, v := range w.vars.defaults {
			if isContainer(v) {
				if err := w.variable(name, true); err != nil {
					return err
				}
			}
		}
		if err := w.selections(op.SelectionSet); err != nil {
			return err
		}
		for _, f := range fragments {
			if err := w.selections(f.SelectionSet); err != nil {
				return err
			}
		}
	}
	return nil
}

// offsetWalker finds the offsets a document gives. The cap check and the
// cost of skipped items (limits.go) both read them through it.
type offsetWalker struct {
	vars *operationVariables // the variables a document names
	// visit receives each offset. overflow is the text of one above any
	// int64 (n is then meaningless), else empty.
	visit func(n int64, overflow string) error
	reads *int // counts the variable values read; may be nil
}

// offsetReading is what one variable gives as offsets: a number of its own,
// or the "offset" keys of the object or list it holds.
type offsetReading struct {
	container bool
	found     bool // largest is an offset
	largest   int64
	overflow  string // the first offset above any int64
}

func isContainer(v interface{}) bool {
	switch v.(type) {
	case map[string]interface{}, []interface{}:
		return true
	}
	return false
}

// offsets reads the offsets of a variable the first time it is asked for.
func (o *operationVariables) offsets(name string) offsetReading {
	v, cache := o.lookup(name)
	if r, ok := cache.offsets[name]; ok {
		return r
	}
	r := offsetReading{container: isContainer(v)}
	w := offsetWalker{reads: &o.request.reads, visit: func(n int64, overflow string) error {
		switch {
		case overflow == "":
			if !r.found || n > r.largest {
				r.found, r.largest = true, n
			}
		case r.overflow == "":
			r.overflow = overflow
		}
		return nil
	}}
	// Neither returns an error: visit returns none.
	if r.container {
		_ = w.value(v)
	} else {
		_ = w.number(v)
	}
	if cache.offsets == nil {
		cache.offsets = map[string]offsetReading{}
	}
	cache.offsets[name] = r
	return r
}

// variable visits what the variable name gives, when it has the wanted shape:
// an object or list holding offsets, or an offset itself.
func (w *offsetWalker) variable(name string, container bool) error {
	r := w.vars.offsets(name)
	if r.container != container {
		return nil
	}
	if r.overflow != "" {
		if err := w.visit(0, r.overflow); err != nil {
			return err
		}
	}
	if r.found {
		return w.visit(r.largest, "")
	}
	return nil
}

func (w *offsetWalker) count() {
	if w.reads != nil {
		*w.reads++
	}
}

// value checks the "offset" keys of a variable value, at any depth.
func (w *offsetWalker) value(v interface{}) error {
	w.count()
	switch x := v.(type) {
	case map[string]interface{}:
		for k, e := range x {
			if k == offsetArgument {
				if err := w.number(e); err != nil {
					return err
				}
			}
			if err := w.value(e); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, e := range x {
			if err := w.value(e); err != nil {
				return err
			}
		}
	}
	return nil
}

func (w *offsetWalker) selections(set *ast.SelectionSet) error {
	if set == nil {
		return nil
	}
	for _, sel := range set.Selections {
		switch s := sel.(type) {
		case *ast.Field:
			for _, arg := range s.Arguments {
				if err := w.argument(arg); err != nil {
					return err
				}
			}
			if err := w.selections(s.SelectionSet); err != nil {
				return err
			}
		case *ast.InlineFragment:
			if err := w.selections(s.SelectionSet); err != nil {
				return err
			}
		}
	}
	return nil
}

// argument checks the offset a field argument gives, directly or inside it.
func (w *offsetWalker) argument(arg *ast.Argument) error {
	if arg.Name != nil && arg.Name.Value == offsetArgument {
		if err := w.astNumber(arg.Value); err != nil {
			return err
		}
	}
	return w.astObjects(arg.Value)
}

// astObjects checks the "offset" fields of object literals inside an
// argument value (pagination: {offset: 5}), and inside variables holding
// objects (pagination: $p).
func (w *offsetWalker) astObjects(v ast.Value) error {
	switch x := v.(type) {
	case *ast.Variable:
		if x.Name != nil {
			return w.variable(x.Name.Value, true)
		}
	case *ast.ObjectValue:
		for _, f := range x.Fields {
			if f.Name != nil && f.Name.Value == offsetArgument {
				if err := w.astNumber(f.Value); err != nil {
					return err
				}
			}
			if err := w.astObjects(f.Value); err != nil {
				return err
			}
		}
	case *ast.ListValue:
		for _, e := range x.Values {
			if err := w.astObjects(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// astNumber checks the value given for an offset: an integer literal, or a
// variable.
func (w *offsetWalker) astNumber(v ast.Value) error {
	switch x := v.(type) {
	case *ast.IntValue:
		n, err := strconv.ParseInt(x.Value, 10, 64)
		if err != nil {
			return w.visit(0, x.Value) // beyond int64
		}
		return w.visit(n, "")
	case *ast.Variable:
		if x.Name != nil {
			return w.variable(x.Name.Value, false)
		}
	}
	return nil
}

// number checks a variable value read as an Int the way the executor reads
// it (a number, or a numeric string). A value the executor refuses is left to
// it, except a number too large for an Int, which is over any cap.
func (w *offsetWalker) number(v interface{}) error {
	w.count()
	if n, ok := v.(json.Number); ok {
		v = n.String()
	}
	if n, ok := graphql.Int.ParseValue(v).(int); ok {
		return w.visit(int64(n), "")
	}
	if f, ok := v.(float64); ok && f > math.MaxInt32 {
		return w.visit(0, strconv.FormatFloat(f, 'f', -1, 64))
	}
	if s, ok := v.(string); ok {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > math.MaxInt32 {
			return w.visit(0, s)
		}
	}
	return nil
}
