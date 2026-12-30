package jsonrpc

// ErrorInfo describes one error code the server answers.
type ErrorInfo struct {
	// Name is what the code is called in the version 2 OpenRPC document.
	Name    string
	Code    int
	Message string // a short text; an answer may say more
	Meaning string
}

// ErrorTable returns every error code the JSON-RPC methods answer, built-in
// and chain ones. A new code is added here; names may share a code.
func ErrorTable() []ErrorInfo {
	return []ErrorInfo{
		{"ParseError", ParseError, "parse error", "the request is not readable JSON"},
		{"InvalidRequest", InvalidRequest, "invalid request", "the JSON is not a request object, or the batch is empty or too large"},
		{"MethodNotFound", MethodNotFound, "method not found", "the protocol does not serve the method"},
		{"InvalidParams", InvalidParams, "invalid params", "the params are not what the method takes"},
		{"InternalError", InternalError, "internal error", "the server failed"},
		{"FilterNotFound", FilterNotFound, "filter not found", "there is no such filter"},
		{"InvalidBlockRange", InvalidBlockRange, "invalid block range params", "the from block is after the to block"},
		{"Unauthorized", Unauthorized, "unauthorized", "the method needs an API key"},
		{"Forbidden", Forbidden, "forbidden", "the API key lacks the scope the method needs"},
		{"RateLimited", RateLimited, "rate limit exceeded", "a batch asked for more than the rate limit allows"},
		{"SnapshotUnavailable", SnapshotUnavailable, "query snapshot unavailable", "the stored data cannot be read as one consistent view"},
		{"ExecutionCallsUnavailable", SnapshotUnavailable, "execution_calls_unavailable", "the calls could not be read, or the request ended before they were"},
		{"ExecutionCallsNotCollected", ExecutionCallsNotCollected, "execution_calls_not_collected", "the calls of the asked range are not collected"},
		{"ExecutionCallCursorStale", ExecutionCallCursorStale, "execution_call_cursor_stale", "a call cursor no longer matches the stored data"},
		{"AddressIndexIncomplete", AddressIndexIncomplete, "address index is not complete", "the address.index feature is off or has not processed every indexed block"},
		{"IndexIncomplete", IndexIncomplete, indexIncompleteMessage, "a feature the method reads is off or has not processed every indexed block; data.feature names it"},
		{"LimitExceeded", LimitExceeded, "limit exceeded", "more blocks, rows or filters than the server allows"},
		{"RequestTimeout", RequestTimeout, "execution time limit exceeded", "the calls of the request took longer than api.jsonrpc.max_execution_time"},
		{"ServerBusy", ServerBusy, "too many statistic queries are running", "api.max_concurrent_statistics statistic queries of the chain are running; the call may be repeated"},
	}
}
