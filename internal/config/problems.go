package config

import (
	"encoding"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/0xmhha/indexer-go/execwire/configfile"
)

const (
	// maxProblems is how many problems of one file a message names.
	maxProblems = 10
	// maxDepth is how deep the values of a file may be nested.
	maxDepth = 32
	// mergeKey is YAML's key that copies another mapping into its own.
	mergeKey = "<<"
)

// inputError says why a configuration file is refused: which settings, on
// which lines. It repeats nothing of the file but the names of settings that
// exist: a value may be a password, and an API key a little out of place is
// read as a name. It is a configfile.ErrInput.
type inputError struct{ reason string }

func (e *inputError) Error() string { return "invalid configuration file: " + e.reason }
func (e *inputError) Unwrap() error { return configfile.ErrInput }

// problem is one reason to refuse a document. A structural one is refused
// before any value is decoded.
type problem struct {
	line       int
	path       string
	text       string
	structural bool
}

func (p problem) String() string {
	if p.path == "" {
		return fmt.Sprintf("line %d: %s", p.line, p.text)
	}
	return fmt.Sprintf("line %d: %s: %s", p.line, p.path, p.text)
}

// problemsError is the error of a refused document, naming the first
// problems in the order of the file.
func problemsError(found []problem) error {
	if len(found) == 0 {
		return &inputError{"a value does not fit its setting"}
	}
	slices.SortStableFunc(found, func(a, b problem) int { return a.line - b.line })
	var texts []string
	for _, p := range found[:min(len(found), maxProblems)] {
		texts = append(texts, p.String())
	}
	if more := len(found) - maxProblems; more > 0 {
		texts = append(texts, fmt.Sprintf("and %d more", more))
	}
	return &inputError{strings.Join(texts, "; ")}
}

var yamlErrorLine = regexp.MustCompile(`line (\d+)`)

// syntaxError keeps only the line of a parser's error, whose text may quote
// the file. The line may be where the section around the error begins.
func syntaxError(err error) error {
	if m := yamlErrorLine.FindStringSubmatch(err.Error()); m != nil {
		return &inputError{"line " + m[1] + " or later: not valid YAML"}
	}
	return &inputError{"not valid YAML"}
}

// problemFinder walks a document next to the types it is decoded into.
type problemFinder struct{ found []problem }

// findProblems lists what is wrong with a document read into t. The decoder
// decides about types and unknown keys; this only says where they are.
func findProblems(root *yaml.Node, t reflect.Type) []problem {
	var f problemFinder
	f.walk(root, t, "", root.Line, 0)
	return f.found
}

func (f *problemFinder) add(line int, path, text string) {
	f.found = append(f.found, problem{line: line, path: path, text: text})
}

func (f *problemFinder) refuse(line int, path, text string) {
	f.found = append(f.found, problem{line: line, path: path, text: text, structural: true})
}

// walk checks n, which is read into t and named on line. A nil t is a part
// no setting reads: only its structure is checked.
func (f *problemFinder) walk(n *yaml.Node, t reflect.Type, path string, line, depth int) {
	switch {
	case depth > maxDepth:
		f.refuse(line, path, "nested too deep")
		return
	case n.Kind == yaml.AliasNode:
		f.refuse(line, path, "YAML aliases are not supported")
		return
	case n.Kind == yaml.DocumentNode:
		for _, child := range n.Content {
			f.walk(child, t, path, child.Line, depth+1)
		}
		return
	case t != nil && n.Tag == "!!null":
		if !nullable(t) {
			f.refuse(line, path, "empty; remove it or give it a value")
		}
		t = nil // a list or a map may carry the tag too
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if want := expected(n, t); want != "" {
		f.add(line, path, "expected "+want)
		t = nil
	}
	switch n.Kind {
	case yaml.MappingNode:
		f.mapping(n, t, path, depth)
	case yaml.SequenceNode:
		for i, child := range n.Content {
			f.walk(child, elem(t), fmt.Sprintf("%s[%d]", path, i), child.Line, depth+1)
		}
	}
}

func (f *problemFinder) mapping(n *yaml.Node, t reflect.Type, path string, depth int) {
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		child, known, at := elem(t), true, path
		switch {
		case child != nil:
			at += ".*" // the entry's name is the operator's own
		case t != nil && t.Kind() == reflect.Struct:
			if child, known = field(t, key.Value); child != nil {
				at = strings.TrimPrefix(path+"."+key.Value, ".")
			}
		}
		switch {
		case key.Kind != yaml.ScalarNode:
			f.refuse(key.Line, path, "a name must be plain text")
		case key.Value == mergeKey:
			f.refuse(key.Line, path, "YAML merge keys are not supported")
			continue
		case seen[key.Value]:
			f.refuse(key.Line, at, "given twice")
		case !known:
			f.add(key.Line, at, "unknown setting")
		}
		seen[key.Value] = true
		f.walk(value, child, at, key.Line, depth+1)
	}
}

var (
	textType     = reflect.TypeFor[encoding.TextUnmarshaler]()
	durationType = reflect.TypeFor[time.Duration]()
	featureType  = reflect.TypeFor[FeatureConfig]()
	removedType  = reflect.TypeFor[RemovedSection]()
)

func nullable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return true
	}
	return false
}

// expected describes the value t takes when n is not one, "" otherwise.
func expected(n *yaml.Node, t reflect.Type) string {
	if t == nil || t == removedType || t.Kind() == reflect.Interface {
		return ""
	}
	if !reflect.PointerTo(t).Implements(textType) {
		switch t.Kind() {
		case reflect.Struct, reflect.Map:
			if n.Kind != yaml.MappingNode {
				return "a section"
			}
			return ""
		case reflect.Slice, reflect.Array:
			if n.Kind != yaml.SequenceNode {
				return "a list"
			}
			return ""
		}
	}
	if n.Kind == yaml.ScalarNode && n.Decode(reflect.New(t).Interface()) == nil {
		return ""
	}
	switch {
	case t == durationType:
		return "a duration such as 10s"
	case t.Kind() == reflect.Bool:
		return "true or false"
	case t.Kind() == reflect.String:
		return "text"
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		return "a whole number"
	case t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64:
		return "a number"
	}
	return "another kind of value"
}

// elem is the type of the entries of a list or a map.
func elem(t reflect.Type) reflect.Type {
	if t == nil {
		return nil
	}
	switch t.Kind() {
	case reflect.Map, reflect.Slice, reflect.Array:
		return t.Elem()
	}
	return nil
}

// field is the type of the setting name of the section t. A feature reads
// its other settings itself, and a removed section reads none.
func field(t reflect.Type, name string) (reflect.Type, bool) {
	for i := range t.NumField() {
		f := t.Field(i)
		tag, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if tag == "" {
			tag = strings.ToLower(f.Name)
		}
		if f.IsExported() && tag != "-" && tag == name {
			return f.Type, true
		}
	}
	return nil, t == featureType || t == removedType
}
