package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Code is a JSON-RPC error code.
type Code int

// The codes this server answers with. -32020 to -32099 are reserved by the
// specification: only codes it defines there are used.
const (
	CodeParseError     Code = -32700
	CodeInvalidRequest Code = -32600
	CodeMethodNotFound Code = -32601
	CodeInvalidParams  Code = -32602
	CodeInternal       Code = -32603
	// CodeLimitExceeded answers a call over a quota. It is an application
	// code, outside the range of JSON-RPC, where the specification takes no
	// new codes, and equals the HTTP status.
	CodeLimitExceeded Code = 429
	// CodeHeaderMismatch is for an HTTP transport: a header that disagrees
	// with the body.
	CodeHeaderMismatch     Code = -32020
	CodeUnsupportedVersion Code = -32022
	// codeResourceNotFound is of the revisions before 2026-07-28.
	codeResourceNotFound Code = -32002
)

const (
	jsonrpcVersion = "2.0"
	// maxIDBytes bounds an id as JSON, as every answer repeats it.
	maxIDBytes = 256
)

// Error is a failure answered at the protocol level.
type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
	// missingResource has its own code in the earlier revisions.
	missingResource bool
	// envelope marks a request refused before its method ran.
	envelope bool
	// retryAfter is the seconds of a quota refusal.
	retryAfter int
}

// Error implements error.
func (e *Error) Error() string { return e.Message }

func invalidRequest(message string) *Error {
	return &Error{Code: CodeInvalidRequest, Message: message}
}

func invalidParams(message string) *Error {
	return &Error{Code: CodeInvalidParams, Message: message}
}

// Message is one message of a client, as ParseMessage read it.
type Message struct {
	// Method is empty for a message that cannot be read.
	Method string
	// id is the request id as JSON, nil for a notification or when it
	// cannot be told.
	id     json.RawMessage
	params map[string]any
	// failure, when set, is what the message is answered with.
	failure *Error
	// silent marks a notification or a response: nothing answers it.
	silent bool
}

// ParseMessage reads one message. It never fails: a message that cannot be
// read carries the error Server.Handle answers it with.
func ParseMessage(data []byte) *Message {
	v, err := decodeStrict(data)
	if errors.Is(err, errSyntax) {
		return &Message{failure: &Error{Code: CodeParseError, Message: "parse error: " + err.Error()}}
	}
	if err != nil {
		return &Message{id: recoverID(data), failure: invalidRequest("invalid request: " + err.Error())}
	}
	o, ok := v.(map[string]any)
	if !ok {
		// An array is a batch, which the protocol does not have.
		return &Message{failure: invalidRequest("invalid request: a message is one object")}
	}
	m := &Message{}
	rawID, hasID := o["id"]
	if hasID {
		m.id = encodeID(rawID)
	}
	method, isMethod := o["method"].(string)
	if _, present := o["method"]; !present {
		_, isResult := o["result"]
		_, isError := o["error"]
		if (isResult || isError) && o["jsonrpc"] == jsonrpcVersion {
			// This server asks nothing, so a response is not one of its own.
			return &Message{silent: true}
		}
	}
	params, isObject := o["params"].(map[string]any)
	_, hasParams := o["params"]
	switch {
	case hasID && m.id == nil:
		m.failure = invalidRequest(fmt.Sprintf("invalid request: an id is a string or an integer of at most %d bytes", maxIDBytes))
	case o["jsonrpc"] != jsonrpcVersion:
		m.failure = invalidRequest(`invalid request: jsonrpc must be "2.0"`)
	case !isMethod:
		m.failure = invalidRequest("invalid request: no method")
	case !hasID:
		m.Method, m.params, m.silent = method, params, true
	case hasParams && !isObject:
		m.Method, m.failure = method, invalidParams("invalid params: params must be an object")
	default:
		m.Method, m.params = method, params
	}
	return m
}

// encodeID returns a string or integer id as JSON, or nil for anything else
// and for an id over maxIDBytes.
func encodeID(v any) json.RawMessage {
	var out json.RawMessage
	switch id := v.(type) {
	case string:
		raw, err := encode(id)
		if err != nil {
			return nil
		}
		out = raw
	case json.Number:
		if !strings.ContainsAny(string(id), ".eE") {
			out = json.RawMessage(id)
		}
	}
	if len(out) > maxIDBytes {
		return nil
	}
	return out
}

// recoverID finds the id of a request that is JSON but is refused, so that the
// client can tell which request the refusal answers.
func recoverID(data []byte) json.RawMessage {
	var o map[string]json.RawMessage
	if json.Unmarshal(data, &o) != nil || o["id"] == nil {
		return nil
	}
	v, err := decodeStrict(o["id"])
	if err != nil {
		return nil
	}
	return encodeID(v)
}

// Name is what the request names, params.uri of resources/read and
// params.name of the others, for a transport that checks its headers against
// the body.
func (m *Message) Name() string {
	key := "name"
	if m.Method == methodResourcesRead {
		key = "uri"
	}
	name, _ := m.params[key].(string)
	return name
}

// meta returns params._meta, nil when it is absent.
func (m *Message) meta() map[string]any {
	meta, _ := m.params["_meta"].(map[string]any)
	return meta
}

// ProtocolVersion is the revision the request names, and whether it names one:
// a request that does is of the current revision.
func (m *Message) ProtocolVersion() (string, bool) {
	v, ok := m.meta()[metaVersion]
	version, _ := v.(string)
	return version, ok
}
