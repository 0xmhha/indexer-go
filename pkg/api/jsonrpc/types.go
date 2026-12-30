package jsonrpc

import (
	"encoding/json"
	"fmt"
)

// Request represents a JSON-RPC 2.0 request
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	// ID is the id as the client wrote it: nil when the request has none,
	// "null" when it is null.
	ID json.RawMessage `json:"id"`
}

// Response represents a JSON-RPC 2.0 response
type Response struct {
	JSONRPC string      `json:"jsonrpc"`
	Result  interface{} `json:"result,omitempty"`
	Error   *Error      `json:"error,omitempty"`
	ID      interface{} `json:"id"`
}

// Error represents a JSON-RPC 2.0 error
type Error struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

// Standard JSON-RPC 2.0 error codes
const (
	ParseError          = -32700
	InvalidRequest      = -32600
	MethodNotFound      = -32601
	InvalidParams       = -32602
	InternalError       = -32603
	FilterNotFound      = -32000         // Custom error code for filter not found
	InvalidBlockRange   = FilterNotFound // -32000 as go-ethereum answers a from block after the to block
	BlockNotFound       = FilterNotFound // -32000: the block asked of a balance is not stored
	BalanceNotAvailable = FilterNotFound // -32000: the store holds no balance to answer
	Unauthorized        = -32001         // A method that needs an API key was called without one
	Forbidden           = -32002         // The API key lacks the scope the method needs
	RateLimited         = -32005         // A batch asked for more work than the caller's rate limit allows
	LimitExceeded       = -32060         // A query asks for more blocks, rows or filters than the server allows
	RequestTimeout      = -32061         // The calls of the request reached the execution time limit
	ServerBusy          = -32062         // Too many statistic queries are running; the call may be repeated

	SnapshotUnavailable        = -32050 // The stored data cannot be read as one consistent view
	ExecutionCallsNotCollected = -32051 // The calls of the asked range are not collected
	ExecutionCallCursorStale   = -32052 // A call cursor no longer matches the stored data
	AddressIndexIncomplete     = -32053 // The address index does not cover every indexed block
	IndexIncomplete            = -32054 // An optional feature does not cover every indexed block
)

// NewError creates a new JSON-RPC error
func NewError(code int, message string, data interface{}) *Error {
	return &Error{
		Code:    code,
		Message: message,
		Data:    data,
	}
}

// Error implements the error interface
func (e *Error) Error() string {
	if e.Data != nil {
		return fmt.Sprintf("jsonrpc error %d: %s (data: %v)", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// NewResponse creates a successful JSON-RPC response
func NewResponse(id interface{}, result interface{}) *Response {
	return &Response{
		JSONRPC: "2.0",
		Result:  result,
		ID:      id,
	}
}

// NewErrorResponse creates an error JSON-RPC response
func NewErrorResponse(id interface{}, err *Error) *Response {
	return &Response{
		JSONRPC: "2.0",
		Error:   err,
		ID:      id,
	}
}

// BatchRequest represents a JSON-RPC 2.0 batch request
type BatchRequest []Request

// BatchResponse represents a JSON-RPC 2.0 batch response
type BatchResponse []Response
