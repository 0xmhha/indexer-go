package jsonrpc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"time"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
)

// The OpenRPC document of a handler is generated from its registry. It is
// built once, with the handler.

const (
	// discoverMethod answers the document (OpenRPC service discovery).
	discoverMethod = "rpc.discover"
	// reservedPrefix starts the names JSON-RPC 2.0 reserves.
	reservedPrefix = "rpc."

	openRPCVersion = "1.3.2"
	// protocolVersion is the version of the protocol, not of the build, so
	// that builds serving the same methods answer the same bytes.
	protocolVersion   = "1.0.0"
	protocolVersionV2 = "2.0.0"
	documentTitle     = "indexer-go JSON-RPC API"
	// documentDescription says what the methods with Ethereum names are.
	documentDescription = "The eth_, net_, web3_ and rpc_ methods are a read-only part of the Ethereum API, " +
		"served from indexed data: there is no eth_call, and eth_getBalance answers recorded balances only."

	resultName        = "result"
	resultDescription = "The shape of the result is not described yet."
)

// The string forms the handlers accept, as ECMA 262 patterns. A parameter
// without one takes any string, because its handler does.
const (
	patternAddress      = `^0x[0-9a-fA-F]{40}$`
	patternAddressAnyX  = `^0[xX][0-9a-fA-F]{40}$`
	patternAddressNoX   = `^(0[xX])?[0-9a-fA-F]{40}$`
	patternWordAnyX     = `^0[xX][0-9a-fA-F]{64}$`
	patternDigits       = `^[0-9]+$`
	patternSignedDigits = `^[+-]?[0-9]+$`

	// Integers as Go reads them in base 0: a prefix gives the base, a leading
	// 0 means octal and an underscore may separate digits.
	digitsAnyBase        = `(0[bB](_?[01])+|0[oO](_?[0-7])+|0[xX](_?[0-9a-fA-F])+|0(_?[0-7])*|[1-9](_?[0-9])*)`
	patternNumberAnyBase = `^` + digitsAnyBase + `$`
	patternBigAnyBase    = `^[+-]?` + digitsAnyBase + `$`

	// The block number of a log filter is a name, or a string that begins
	// with a number: the parser ignores what follows it.
	patternBlockNumber = `^(earliest|latest|pending|\s*[1-9]|\s+0|0$|0[^x]|0x$|0x\s*[0-9a-fA-F])`
)

type openRPCDocument struct {
	OpenRPC string          `json:"openrpc"`
	Info    openRPCInfo     `json:"info"`
	Methods []openRPCMethod `json:"methods"`
	// Components is left out of the version 1 document.
	Components *openRPCComponents `json:"components,omitempty"`
}

type openRPCComponents struct {
	Errors map[string]openRPCError `json:"errors"`
	// Schemas are the shapes the results share.
	Schemas map[string]map[string]any `json:"schemas"`
}

type openRPCInfo struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description"`
}

type openRPCMethod struct {
	Name           string         `json:"name"`
	Summary        string         `json:"summary,omitempty"`
	Description    string         `json:"description,omitempty"`
	ParamStructure ParamStructure `json:"paramStructure,omitempty"`
	Params         []openRPCParam `json:"params"`
	Result         openRPCParam   `json:"result"`
	Errors         []openRPCError `json:"errors,omitempty"`
	Deprecated     bool           `json:"deprecated,omitempty"`
	Access         AccessMode     `json:"x-access"`
	Scope          string         `json:"x-scope,omitempty"`
	Undocumented   bool           `json:"x-undocumented,omitempty"`
}

type openRPCParam struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Required    bool           `json:"required,omitempty"`
	Schema      map[string]any `json:"schema"`
}

type openRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// openRPC returns the document that describes the methods of protocol p, in
// name order: the same registry gives the same bytes.
func openRPC(registry map[string]*Spec, p Protocol) (json.RawMessage, error) {
	doc := openRPCDocument{
		OpenRPC: openRPCVersion,
		Info:    openRPCInfo{Title: documentTitle, Version: protocolVersion, Description: documentDescription},
		Methods: make([]openRPCMethod, 0, len(registry)),
	}
	for _, name := range slices.Sorted(maps.Keys(registry)) {
		doc.Methods = append(doc.Methods, describeMethod(registry[name], p))
	}
	if p == ProtocolV2 {
		doc.Info.Version = protocolVersionV2
		errs := map[string]openRPCError{}
		for _, e := range ErrorTable() {
			errs[e.Name] = openRPCError{Code: e.Code, Message: e.Message}
		}
		schemas := map[string]map[string]any{}
		for name, shape := range resultShapes() {
			schemas[name] = shape.schema()
		}
		doc.Components = &openRPCComponents{Errors: errs, Schemas: schemas}
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode the OpenRPC document: %w", err)
	}
	return out, nil
}

func describeMethod(s *Spec, p Protocol) openRPCMethod {
	m := openRPCMethod{
		Name:    s.Name,
		Summary: s.Summary,
		Params:  []openRPCParam{},
		Result:  openRPCParam{Name: resultName, Description: resultDescription, Schema: map[string]any{}},
		Access:  s.Access,
		// Registered with a name and a handler only.
		Undocumented: s.Summary == "" && s.ParamStructure == "" && len(s.Params) == 0,
	}
	if m.Access == "" {
		m.Access = AccessRead
	}
	if p == ProtocolV2 && s.Result != nil {
		m.Result = openRPCParam{Name: resultName, Schema: s.Result.schema()}
	}
	if s.Scope != "" && s.Scope != middleware.ScopePublicRead {
		m.Scope = string(s.Scope)
	}
	// OpenRPC has no paramStructure for a method that ignores its params.
	if s.ParamStructure != ParamsNone {
		m.ParamStructure = s.ParamStructure
		for _, p := range s.Params {
			m.Params = append(m.Params, openRPCParam{
				Name: p.Name, Description: p.description(), Required: p.Required, Schema: p.schema(),
			})
		}
	}
	for _, e := range s.Errors {
		m.Errors = append(m.Errors, openRPCError(e))
	}
	if d := s.Deprecation; d != nil {
		m.Deprecated, m.Description = true, d.text()
	}
	return m
}

// text says why a method is deprecated, what replaces it and until when it
// is served.
func (d *Deprecation) text() string {
	out := "Deprecated."
	if d.Reason != "" {
		out += " " + d.Reason
	}
	if d.Replacement != "" {
		out += " Use " + d.Replacement + "."
	}
	if !d.Sunset.IsZero() {
		out += " Removed after " + d.Sunset.UTC().Format(time.DateOnly) + "."
	}
	return out
}

func (d ParamDescriptor) description() string {
	if d.Description != "" {
		return d.Description
	}
	switch d.Type {
	case ParamAddress:
		return "an address: 20 bytes in hex"
	case ParamHash:
		return "a hash: 32 bytes in hex"
	case ParamDecimal:
		return "a string of decimal digits"
	}
	return ""
}

// schema returns the JSON Schema of the parameter's value.
func (d ParamDescriptor) schema() map[string]any {
	s := d.valueSchema()
	if !d.Nullable {
		return s
	}
	null := map[string]any{"type": "null"}
	if forms, ok := s["anyOf"].([]any); ok {
		return map[string]any{"anyOf": append(forms, null)}
	}
	return map[string]any{"anyOf": []any{s, null}}
}

func (d ParamDescriptor) valueSchema() map[string]any {
	switch d.Type {
	case ParamString, ParamAddress, ParamHash:
		return d.nonEmpty(d.stringSchema(""))
	case ParamDecimal:
		return d.nonEmpty(d.stringSchema(patternSignedDigits))
	case ParamInteger:
		return d.integerSchema()
	case ParamBoolean:
		return map[string]any{"type": "boolean"}
	case ParamNumeric:
		return map[string]any{"anyOf": []any{map[string]any{"type": "number"}, d.stringSchema("")}}
	case ParamStringOrArray:
		return map[string]any{"anyOf": []any{d.singleSchema(), d.arraySchema()}}
	case ParamArray:
		return d.arraySchema()
	case ParamObject:
		return d.objectSchema()
	}
	return map[string]any{} // a type this package does not know: any value
}

func (d ParamDescriptor) integerSchema() map[string]any {
	s := map[string]any{"type": "integer"}
	if d.Minimum != nil {
		s["minimum"] = *d.Minimum
	}
	if d.Maximum != nil {
		s["maximum"] = *d.Maximum
	}
	return s
}

// stringSchema is a string with the descriptor's pattern, or else the given
// one.
func (d ParamDescriptor) stringSchema(pattern string) map[string]any {
	s := map[string]any{"type": "string"}
	if d.Pattern != "" {
		pattern = d.Pattern
	}
	if pattern != "" {
		s["pattern"] = pattern
	}
	return s
}

// nonEmpty refuses "" for a required value, unless the handler takes it.
func (d ParamDescriptor) nonEmpty(s map[string]any) map[string]any {
	if d.Required && !d.MayBeEmpty {
		s["minLength"] = 1
	}
	return s
}

// singleSchema is the schema of the single form of a string-or-array value:
// that of one element, a plain string when the elements are not described.
func (d ParamDescriptor) singleSchema() map[string]any {
	if d.Items == nil {
		return map[string]any{"type": "string"}
	}
	return d.Items.schema()
}

func (d ParamDescriptor) arraySchema() map[string]any {
	s := map[string]any{"type": "array"}
	if d.Items != nil {
		s["items"] = d.Items.schema()
	}
	if d.MinItems > 0 {
		s["minItems"] = d.MinItems
	}
	if d.MaxItems > 0 {
		s["maxItems"] = d.MaxItems
	}
	return s
}

func (d ParamDescriptor) objectSchema() map[string]any {
	s := map[string]any{"type": "object"}
	properties := map[string]any{}
	var required []string
	for _, f := range d.Fields {
		field := f.schema()
		if text := f.description(); text != "" {
			field["description"] = text
		}
		properties[f.Name] = field
		if f.Required {
			required = append(required, f.Name)
		}
	}
	if len(properties) > 0 {
		s["properties"] = properties
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// discover serves rpc.discover with the document of the call's protocol.
func (h *Handler) discover(ctx context.Context, _ json.RawMessage) (interface{}, *Error) {
	p, _ := ctx.Value(protocolKey{}).(Protocol)
	return h.methods(p).document, nil
}

// ServeOpenRPC answers a GET with the OpenRPC document rpc.discover returns.
// The caller decides where it is served and who may ask.
func (s *Server) ServeOpenRPC(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	set := s.handler.methods(s.protocol)
	w.Header().Set("ETag", set.documentTag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(set.document))
}

// documentTag returns the entity tag of a document.
func documentTag(document []byte) string {
	return fmt.Sprintf(`"%x"`, sha256.Sum256(document))
}
