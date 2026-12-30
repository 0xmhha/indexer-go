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
	// public_read needs no key. Names beginning with "notification_" always
	// need notify_write and take no other scope.
	Scope middleware.Scope
	// ScopeSubject is what the scope errors call the method; empty means
	// Name.
	ScopeSubject string
	// NoSnapshot runs a reading method outside the query snapshot, for one
	// that does not read the indexed data.
	NoSnapshot bool
	// Statistic is of a reading method that reads and decodes the blocks or
	// records of a range or of the whole chain: a call of it takes a statistic
	// slot. A method that only counts rows is not one, but for
	// idx_countTransactions.
	Statistic bool
	// keepsLateAnswer is of a reading method that changes state in memory,
	// after its reads, as its last step: a success that comes after the
	// execution time limit is still answered, since the change is made.
	keepsLateAnswer bool
	// Handler serves a method registered from outside the package.
	Handler MethodFunc
	// Protocols are the versions that serve the method. Empty means version 1
	// only, so that a method is no version 2 contract unless it says so.
	Protocols   []Protocol
	Errors      []ErrorDescriptor
	Deprecation *Deprecation
	// Result describes what the method answers, in the version 2 document
	// only; the version 1 document describes no result. Nil leaves it
	// undescribed.
	Result *ResultSchema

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
	// Required means a request without it fails.
	Required    bool
	Description string
	// Fields are the members of an object parameter, when they are described.
	Fields []ParamDescriptor
	// Items describes the elements of an array parameter, or of a
	// string-or-array parameter in either form. Its Name is not used.
	Items *ParamDescriptor
	// Pattern is the ECMA 262 pattern of a string value. Leave it empty when
	// the handler accepts other strings too.
	Pattern string
	// MinItems and MaxItems are the fewest and most elements an array may
	// hold; zero means no bound.
	MinItems, MaxItems int
	// MayBeEmpty says that "" is accepted for a required string, which
	// otherwise is described as not empty.
	MayBeEmpty bool
	// Minimum and Maximum bound an integer; nil means no bound.
	Minimum, Maximum *int
	// Nullable says that null is a value here, as an array element can be.
	Nullable bool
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

// protocols returns the versions that serve the method.
func (s *Spec) protocols() []Protocol {
	if len(s.Protocols) == 0 {
		return []Protocol{ProtocolV1}
	}
	return s.Protocols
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

// patterned returns p with the pattern of the strings it takes.
func patterned(p ParamDescriptor, pattern string) ParamDescriptor {
	p.Pattern = pattern
	return p
}

// described returns p with a description.
func described(p ParamDescriptor, text string) ParamDescriptor {
	p.Description = text
	return p
}

func bound(n int) *int { return &n }

// unsigned returns p as an integer that cannot be negative.
func unsigned(p ParamDescriptor) ParamDescriptor {
	p.Minimum = bound(0)
	return p
}

// each returns the array parameter p with the description of its elements.
func each(p ParamDescriptor, item ParamDescriptor) ParamDescriptor {
	p.Items = &item
	return p
}

// pageParams are the parameters of a paged list.
func pageParams(first ...ParamDescriptor) []ParamDescriptor {
	return append(first,
		optional("limit", ParamInteger),
		optional("offset", ParamInteger),
		optional("after", ParamString))
}
