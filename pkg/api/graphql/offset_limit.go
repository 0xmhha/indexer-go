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
func checkDocumentOffset(doc *ast.Document, variables map[string]interface{}, max int) error {
	if max <= 0 {
		return nil
	}
	var fragments []*ast.FragmentDefinition
	for _, def := range doc.Definitions {
		if f, ok := def.(*ast.FragmentDefinition); ok {
			fragments = append(fragments, f)
		}
	}
	w := offsetWalker{max: max}
	for _, def := range doc.Definitions {
		op, ok := def.(*ast.OperationDefinition)
		if !ok {
			continue
		}
		w.variables = withVariableDefaults(variables, op.VariableDefinitions)
		if err := w.variablesObjects(); err != nil {
			return err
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

type offsetWalker struct {
	max       int
	variables map[string]interface{}
}

// variablesObjects checks the "offset" keys inside the object variables.
func (w *offsetWalker) variablesObjects() error {
	for _, v := range w.variables {
		if err := w.value(v); err != nil {
			return err
		}
	}
	return nil
}

// value checks the "offset" keys of a variable value, at any depth.
func (w *offsetWalker) value(v interface{}) error {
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
				if arg.Name != nil && arg.Name.Value == offsetArgument {
					if err := w.astNumber(arg.Value); err != nil {
						return err
					}
				}
				if err := w.astObjects(arg.Value); err != nil {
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

// astObjects checks the "offset" fields of object literals inside an
// argument value (pagination: {offset: 5}).
func (w *offsetWalker) astObjects(v ast.Value) error {
	switch x := v.(type) {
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
			return port.OffsetOverflow(x.Value, w.max) // beyond int64
		}
		return port.CheckOffset(n, w.max)
	case *ast.Variable:
		if x.Name != nil {
			return w.number(w.variables[x.Name.Value])
		}
	}
	return nil
}

// number checks a variable value read as an Int the way the executor reads
// it (a number, or a numeric string). A value the executor refuses is left to
// it, except a number too large for an Int, which is over any cap.
func (w *offsetWalker) number(v interface{}) error {
	if n, ok := v.(json.Number); ok {
		v = n.String()
	}
	if n, ok := graphql.Int.ParseValue(v).(int); ok {
		return port.CheckOffset(int64(n), w.max)
	}
	if f, ok := v.(float64); ok && f > math.MaxInt32 {
		return port.OffsetOverflow(strconv.FormatFloat(f, 'f', -1, 64), w.max)
	}
	if s, ok := v.(string); ok {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f > math.MaxInt32 {
			return port.OffsetOverflow(s, w.max)
		}
	}
	return nil
}
