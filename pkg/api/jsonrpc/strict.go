package jsonrpc

// How version 2 reads a request: the request object by its exact member
// names, and by-name params against the method's description.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"
)

// maxEchoedName is how many bytes of a name the caller sent an error repeats.
const maxEchoedName = 64

// jsonSpace is what JSON allows around a value.
const jsonSpace = " \t\r\n"

// handleStrict answers a version 2 request body. JSON that cannot be read is
// a parse error; JSON that is read but is no request object is an invalid
// request, for the body or for one element of a batch.
func (s *Server) handleStrict(w http.ResponseWriter, r *http.Request, t requestTime, body []byte) {
	var whole json.RawMessage
	if err := json.Unmarshal(body, &whole); err != nil {
		s.logger.Debug("failed to parse request", zap.Error(err))
		s.writeErrorResponse(w, nil, NewError(ParseError, "parse error", err.Error()))
		return
	}
	value := bytes.Trim(body, jsonSpace)
	if value[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(value, &batch); err != nil {
			s.writeErrorResponse(w, nil, NewError(ParseError, "parse error", err.Error()))
			return
		}
		s.runBatch(w, r, t, len(batch), func(i int) (*Request, *Response) { return s.parseObject(batch[i]) })
		return
	}
	resp, answered := s.answerObject(r.Context(), t, value)
	if !answered {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.writeResponse(w, resp)
}

// answerObject runs the request that value, a JSON value without space around
// it, holds.
func (s *Server) answerObject(ctx context.Context, t requestTime, value json.RawMessage) (*Response, bool) {
	req, invalid := s.parseObject(value)
	if invalid != nil {
		return invalid, true
	}
	return s.answer(ctx, t, req)
}

// parseObject returns the request that value holds, or the answer when it
// holds none. An id that is no string, number or null is not readable and is
// answered as null.
func (s *Server) parseObject(value json.RawMessage) (*Request, *Response) {
	invalid := func(id json.RawMessage) (*Request, *Response) {
		countCall(s.protocol, "", false)
		return nil, NewErrorResponse(responseID(id), NewError(InvalidRequest, "invalid request", nil))
	}
	if len(value) == 0 || value[0] != '{' {
		return invalid(nil)
	}
	members, exact := requestMembers(value)
	id := members["id"]
	if len(id) > 0 && (id[0] == '{' || id[0] == '[' || id[0] == 't' || id[0] == 'f') {
		return invalid(nil)
	}
	version, versionOK := stringMember(members, "jsonrpc")
	method, methodOK := stringMember(members, "method")
	if !exact || !versionOK || !methodOK {
		return invalid(id)
	}
	return &Request{JSONRPC: version, Method: method, Params: members["params"], ID: id}, nil
}

// requestMemberNames are the members of a request object.
var requestMemberNames = []string{"jsonrpc", "id", "method", "params"}

// requestMembers returns the members of a request object by name. It reports
// false when one is written twice or in another case: ignoring "Params" or
// "Id" would run another call than the one that was meant. Members with other
// names are left out.
func requestMembers(value json.RawMessage) (map[string]json.RawMessage, bool) {
	members := make(map[string]json.RawMessage, len(requestMemberNames))
	dec := json.NewDecoder(bytes.NewReader(value))
	if _, err := dec.Token(); err != nil { // the opening brace
		return members, false
	}
	exact := true
	for dec.More() {
		token, err := dec.Token()
		name, isName := token.(string)
		var member json.RawMessage
		if err != nil || !isName || dec.Decode(&member) != nil {
			return members, false
		}
		i := slices.IndexFunc(requestMemberNames, func(n string) bool { return strings.EqualFold(n, name) })
		if i < 0 {
			continue
		}
		_, repeated := members[name]
		if repeated || requestMemberNames[i] != name {
			exact = false
			continue
		}
		members[name] = member
	}
	return members, exact
}

// stringMember returns a member that is a string, or "" when there is none.
// It reports false for a member of another kind.
func stringMember(members map[string]json.RawMessage, name string) (string, bool) {
	raw, ok := members[name]
	if !ok {
		return "", true
	}
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// clip cuts a name the caller sent to what an error may repeat.
func clip(name string) string {
	if len(name) <= maxEchoedName {
		return name
	}
	end := maxEchoedName
	for end > 0 && !utf8.RuneStart(name[end]) {
		end--
	}
	return name[:end] + "..."
}

func invalidParams(detail string) *Error { return NewError(InvalidParams, "invalid params", detail) }

// checkNamedParams holds the params of a version 2 call to the description of
// its method, and returns the params to run it with. By-name params are an
// object that names only described members, each once; without a required
// one they may be left out or null. A method that takes none accepts no
// value in them. Params by position are the method's to check.
func checkNamedParams(spec *Spec, params json.RawMessage) (json.RawMessage, *Error) {
	value := bytes.Trim(params, jsonSpace)
	absent := len(value) == 0 || string(value) == "null"
	object := len(value) > 0 && value[0] == '{'
	switch spec.ParamStructure {
	case ParamsNone:
		if !absent && !emptyContainer(value) {
			return nil, invalidParams("the method takes no params")
		}
		return params, nil
	case ParamsByName:
		required := slices.ContainsFunc(spec.Params, func(p ParamDescriptor) bool { return p.Required })
		if absent && !required {
			return json.RawMessage("{}"), nil
		}
		if !object {
			return nil, invalidParams("params must be an object")
		}
	case ParamsEither:
		if !object {
			return params, nil
		}
	default:
		return params, nil
	}
	return params, checkMemberNames(value, spec.Params, "")
}

// emptyContainer reports whether value is {} or [], with or without space
// inside.
func emptyContainer(value []byte) bool {
	if len(value) < 2 {
		return false
	}
	first, last := value[0], value[len(value)-1]
	return (first == '{' && last == '}' || first == '[' && last == ']') &&
		len(bytes.Trim(value[1:len(value)-1], jsonSpace)) == 0
}

// checkMemberNames refuses a member of the object raw that members does not
// describe, one in another case included, and a member written twice. path
// leads to the object and is made of described names.
func checkMemberNames(raw json.RawMessage, members []ParamDescriptor, path string) *Error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil { // the opening brace
		return invalidParams("params are not readable")
	}
	seen := make(map[string]bool, len(members))
	for dec.More() {
		token, err := dec.Token()
		name, isName := token.(string)
		if err != nil || !isName {
			return invalidParams("params are not readable")
		}
		i := slices.IndexFunc(members, func(p ParamDescriptor) bool { return p.Name == name })
		if i < 0 {
			return invalidParams(fmt.Sprintf("unknown member %q", path+clip(name)))
		}
		if seen[name] {
			return invalidParams(fmt.Sprintf("repeated member %q", path+name))
		}
		seen[name] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return invalidParams("params are not readable")
		}
		if rpcErr := checkValueNames(value, members[i], path+name); rpcErr != nil {
			return rpcErr
		}
	}
	return nil
}

// checkValueNames checks the objects a value holds whose fields are
// described. A value of another kind is the method's to refuse.
func checkValueNames(raw json.RawMessage, d ParamDescriptor, path string) *Error {
	switch {
	case len(raw) == 0:
	case raw[0] == '{' && len(d.Fields) > 0:
		return checkMemberNames(raw, d.Fields, path+".")
	case raw[0] == '[' && d.Items != nil:
		var elements []json.RawMessage
		if err := json.Unmarshal(raw, &elements); err != nil {
			return invalidParams("params are not readable")
		}
		for i, element := range elements {
			if rpcErr := checkValueNames(element, *d.Items, fmt.Sprintf("%s[%d]", path, i)); rpcErr != nil {
				return rpcErr
			}
		}
	}
	return nil
}
