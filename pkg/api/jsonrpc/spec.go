package jsonrpc

import (
	"context"
	"encoding/json"
	"time"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
)

// Spec describes one method: what it takes, what a caller needs to use it
// and how the dispatcher runs it.
type Spec struct {
	Name    string
	Summary string
	// Params are the members of the params object (ParamsByName) or the
	// elements of the params array (ParamsByPosition), in order.
	Params []ParamDescriptor
	// ParamStructure is empty for a method registered without a
	// description (RegisterMethod).
	ParamStructure ParamStructure
	// Access says whether the method changes what the indexer stores or
	// sends anything out. A mutation runs without the query snapshot.
	// Empty means AccessRead.
	Access AccessMode
	// Scope is the scope the caller's API key must hold; empty or
	// public_read needs no key. Names beginning with "notification_" need
	// notify_write whatever the Spec says.
	Scope middleware.Scope
	// ScopeSubject is what the scope errors call the method; empty means
	// Name.
	ScopeSubject string
	// NoSnapshot runs a reading method outside the query snapshot, for one
	// that does not read the indexed data.
	NoSnapshot bool
	// Handler serves a method registered from outside the package.
	Handler     MethodFunc
	Errors      []ErrorDescriptor
	Deprecation *Deprecation

	// builtin serves a method of this package, which needs the Handler's
	// own state.
	builtin func(*Handler, context.Context, json.RawMessage) (interface{}, *Error)
}

// ParamStructure is the form a method's params take.
type ParamStructure string

// The forms of params.
const (
	ParamsByName     ParamStructure = "by-name"     // an object
	ParamsByPosition ParamStructure = "by-position" // an array
	ParamsEither     ParamStructure = "either"
	ParamsNone       ParamStructure = "none" // params are ignored
)

// AccessMode is what a method does with data.
type AccessMode string

// The access modes.
const (
	AccessRead   AccessMode = "read"
	AccessMutate AccessMode = "mutate"
)

// ParamType is the kind of JSON value a parameter takes.
type ParamType string

// The parameter types.
const (
	ParamString        ParamType = "string"
	ParamAddress       ParamType = "address" // a string of 20 bytes in hex
	ParamHash          ParamType = "hash"    // a string of 32 bytes in hex
	ParamDecimal       ParamType = "decimal" // a string of decimal digits
	ParamInteger       ParamType = "integer"
	ParamBoolean       ParamType = "boolean"
	ParamNumeric       ParamType = "number-or-string"
	ParamStringOrArray ParamType = "string-or-array"
	ParamObject        ParamType = "object"
	ParamArray         ParamType = "array"
)

// ParamDescriptor describes one parameter.
type ParamDescriptor struct {
	Name string
	Type ParamType
	// Required means the method refuses a request without it.
	Required    bool
	Description string
	// Fields are the members of an object parameter, when they are described.
	Fields []ParamDescriptor
}

// ErrorDescriptor is an error a method may answer beyond the common ones.
type ErrorDescriptor struct {
	Code    int
	Message string
}

// Deprecation marks a method that is to be removed.
type Deprecation struct {
	Reason      string
	Replacement string
	Sunset      time.Time // zero: no date set
}

// scopeSubject returns what the scope errors call the method.
func (s *Spec) scopeSubject() string {
	if s.ScopeSubject != "" {
		return s.ScopeSubject
	}
	return s.Name
}

// usesSnapshot reports whether the method runs inside a query snapshot.
func (s *Spec) usesSnapshot() bool { return !s.NoSnapshot && s.Access != AccessMutate }

func required(name string, t ParamType) ParamDescriptor {
	return ParamDescriptor{Name: name, Type: t, Required: true}
}

func optional(name string, t ParamType) ParamDescriptor {
	return ParamDescriptor{Name: name, Type: t}
}

// pageParams are the parameters of a paged list.
func pageParams(first ...ParamDescriptor) []ParamDescriptor {
	return append(first,
		optional("limit", ParamInteger),
		optional("offset", ParamInteger),
		optional("after", ParamString))
}
