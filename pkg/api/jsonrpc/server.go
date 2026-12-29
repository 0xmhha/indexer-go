package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"go.uber.org/zap"
)

// Server handles JSON-RPC HTTP requests
type Server struct {
	handler *Handler
	logger  *zap.Logger
	// protocol is what the requests are served as; empty means version 1.
	protocol Protocol

	// The options below are off for version 1, whose answers existing clients
	// depend on, and on for version 2.

	// silentNotifications leaves a request without an id unanswered, as
	// JSON-RPC 2.0 asks; its method still runs.
	silentNotifications bool
	// explicitNullResult writes "result": null for a method that succeeds
	// with no value, instead of leaving the member out.
	explicitNullResult bool
}

// NewServer creates a new JSON-RPC server
func NewServer(store port.QueryStore, logger *zap.Logger) *Server {
	return NewServerWithOptions(store, logger, Options{})
}

// NewServerWithOptions creates a new JSON-RPC server with options.
func NewServerWithOptions(store port.QueryStore, logger *zap.Logger, opts Options) *Server {
	return &Server{
		handler:  NewHandlerWithOptions(store, logger, opts),
		logger:   logger,
		protocol: ProtocolV1,
	}
}

// ProtocolView serves another protocol over a Server's handler, so that
// filters, notifications and limits are the same on both. It has nothing of
// its own to close.
type ProtocolView struct{ server Server }

// V2 returns the view that serves version 2.
func (s *Server) V2() *ProtocolView {
	return &ProtocolView{server: Server{handler: s.handler, logger: s.logger, protocol: ProtocolV2,
		silentNotifications: true, explicitNullResult: true}}
}

// ServeHTTP implements http.Handler.
func (v *ProtocolView) ServeHTTP(w http.ResponseWriter, r *http.Request) { v.server.ServeHTTP(w, r) }

// ServeOpenRPC answers a GET with the view's OpenRPC document.
func (v *ProtocolView) ServeOpenRPC(w http.ResponseWriter, r *http.Request) {
	v.server.ServeOpenRPC(w, r)
}

// MethodNames returns the names of the methods the view serves, sorted.
func (v *ProtocolView) MethodNames() []string { return v.server.MethodNames() }

// SetMaxFiltersPerClient sets how many filters one client may hold.
func (s *Server) SetMaxFiltersPerClient(n int) { s.handler.filterManager.SetMaxFiltersPerClient(n) }

// Close stops the server's background work (the filter manager's cleanup).
func (s *Server) Close() { s.handler.Close() }

// MethodNames returns the names of the version 1 methods the server serves,
// sorted: the built-in ones and those registered before the server was made.
func (s *Server) MethodNames() []string {
	return slices.Sorted(maps.Keys(s.handler.methods(s.protocol).registry))
}

// ServeHTTP implements http.Handler
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Only accept POST requests
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Limit request body size to prevent memory exhaustion (2MB)
	const maxRequestBodySize = 2 << 20 // 2 MB
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)

	// Read request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.logger.Error("failed to read request body", zap.Error(err))
		// The size limit is the caller's to know; another read failure may
		// name addresses of the server's network.
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			err = publicerror.Input(err)
		}
		s.writeErrorResponse(w, nil, NewError(ParseError, "request body too large or unreadable", publicerror.Text(err)))
		return
	}
	defer func() { _ = r.Body.Close() }()

	// The time of the calls starts here: reading the body is the client's.
	t := s.handler.startRequestTime()

	if s.protocol == ProtocolV2 {
		s.handleStrict(w, r, t, body)
		return
	}

	// Check if it's a batch request
	var isBatch bool
	var firstChar byte
	for _, b := range body {
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' {
			continue
		}
		firstChar = b
		break
	}
	isBatch = firstChar == '['

	if isBatch {
		s.handleBatchRequest(w, r, t, body)
	} else {
		s.handleSingleRequest(w, r, t, body)
	}
}

// handleSingleRequest handles a single JSON-RPC request
func (s *Server) handleSingleRequest(w http.ResponseWriter, r *http.Request, t requestTime, body []byte) {
	var req Request
	if err := json.Unmarshal(body, &req); err != nil {
		s.logger.Error("failed to parse request", zap.Error(err))
		s.writeErrorResponse(w, nil, NewError(ParseError, "parse error", err.Error()))
		return
	}

	resp, answered := s.answer(r.Context(), t, &req)
	if !answered {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.writeResponse(w, resp)
}

// handleBatchRequest handles a batch of JSON-RPC requests
func (s *Server) handleBatchRequest(w http.ResponseWriter, r *http.Request, t requestTime, body []byte) {
	var batch BatchRequest
	if err := json.Unmarshal(body, &batch); err != nil {
		s.logger.Error("failed to parse batch request", zap.Error(err))
		s.writeErrorResponse(w, nil, NewError(ParseError, "parse error", err.Error()))
		return
	}

	s.runBatch(w, r, t, len(batch), func(i int) (*Request, *Response) { return &batch[i], nil })
}

// maxBatchResponseBytes bounds the encoded answers of one batch, so that a
// hundred large results are not held at once. A single call is not bounded.
const maxBatchResponseBytes = 32 << 20

// batchElement returns the i-th request of a batch, or the answer of an
// element that is no request object.
type batchElement func(i int) (*Request, *Response)

// runBatch answers a batch of n requests.
func (s *Server) runBatch(w http.ResponseWriter, r *http.Request, t requestTime, n int, element batchElement) {
	// Empty batch is invalid
	if n == 0 {
		s.writeErrorResponse(w, nil, NewError(InvalidRequest, "empty batch", nil))
		return
	}

	// Limit batch size to prevent DoS via large batch arrays
	const maxBatchSize = 100
	if n > maxBatchSize {
		s.logger.Warn("batch request too large",
			zap.Int("batch_size", n),
			zap.Int("max_batch_size", maxBatchSize))
		s.writeErrorResponse(w, nil, NewError(InvalidRequest, "batch too large (max 100 requests)", nil))
		return
	}

	ctx := r.Context()

	// The rate limiter took one token for the request; the other items cost
	// one each. Run none of them when the bucket cannot pay, rather than a
	// prefix of the batch.
	if !middleware.ChargeFrom(ctx)(n - 1) {
		s.writeBatchRateLimited(w)
		return
	}

	// Every answer is encoded once, as soon as its method returns, and only
	// the bytes are kept.
	answers := make([][]byte, 0, n)
	size := 0
	full := false

	for i := range n {
		if ctx.Err() != nil {
			// The client left: stop working and write nothing.
			return
		}
		req, invalid := element(i)
		if full {
			if resp, answered := s.refuse(req, invalid, tooLargeError); answered {
				answers = append(answers, s.encodeElement(resp))
			}
			continue
		}
		resp, answered := invalid, true
		switch {
		case invalid == nil:
			resp, answered = s.answer(ctx, t, req)
		case t.over():
			resp, answered = s.refuse(req, invalid, s.timeoutError(t))
		}
		if !answered {
			continue
		}
		encoded := s.encodeElement(resp)
		size += len(encoded)
		if size > maxBatchResponseBytes {
			s.logger.Warn("batch response too large",
				zap.Int("batch_size", n),
				zap.Int("max_batch_response_bytes", maxBatchResponseBytes))
			full = true
			encoded = s.encodeElement(tooLargeResponse(resp.ID))
		}
		answers = append(answers, encoded)
	}

	if len(answers) == 0 {
		// Only notifications: there is nothing to say, not even "[]".
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.writeBatch(w, answers)
}

// refuse answers an element whose method does not run: one that comes after
// the bound of a batch's answers was passed, or after the request's time. why
// makes the error from the method's name. It returns false for a notification
// that is to be left unanswered.
func (s *Server) refuse(req *Request, invalid *Response, why func(method string) *Error) (*Response, bool) {
	if invalid != nil {
		return NewErrorResponse(invalid.ID, why("")), true
	}
	if s.silentNotifications && req.ID == nil && req.JSONRPC == "2.0" && req.Method != "" {
		return nil, false
	}
	// A refused call is counted like any other.
	_, served := s.handler.methods(s.protocol).registry[req.Method]
	countCall(s.protocol, req.Method, served)
	return NewErrorResponse(responseID(req.ID), why(req.Method)), true
}

// timeoutError makes the error of a call that the time t kept from starting.
func (s *Server) timeoutError(t requestTime) func(string) *Error {
	return func(method string) *Error { return s.handler.timedOut(method, t) }
}

func tooLargeError(string) *Error { return NewError(LimitExceeded, "response too large", nil) }

func tooLargeResponse(id interface{}) *Response {
	return NewErrorResponse(id, tooLargeError(""))
}

// encodeElement returns the bytes of one answer of a batch. An answer that
// cannot be encoded fails alone.
func (s *Server) encodeElement(resp *Response) []byte {
	encoded, err := json.Marshal(resp)
	if err == nil {
		return encoded
	}
	s.logger.Error("failed to encode batch response", zap.Error(err))
	encoded, err = json.Marshal(NewErrorResponse(resp.ID, NewError(InternalError, "failed to encode response", nil)))
	if err != nil {
		s.logger.Error("failed to encode batch error response", zap.Error(err))
		return []byte("null")
	}
	return encoded
}

// writeBatch writes the encoded answers as an array, without putting them
// into one buffer first.
func (s *Server) writeBatch(w http.ResponseWriter, answers [][]byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	separator := []byte{'['}
	for _, answer := range answers {
		for _, part := range [][]byte{separator, answer} {
			if _, err := w.Write(part); err != nil {
				s.logger.Debug("failed to write batch response", zap.Error(err))
				return
			}
		}
		separator = []byte{','}
	}
	if _, err := w.Write([]byte("]\n")); err != nil {
		s.logger.Debug("failed to write batch response", zap.Error(err))
	}
}

// writeBatchRateLimited answers a batch the caller's rate limit cannot pay for.
func (s *Server) writeBatchRateLimited(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusTooManyRequests)
	resp := NewErrorResponse(nil, NewError(RateLimited, "rate limit exceeded: a batch costs one request per item", nil))
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		s.logger.Error("failed to encode rate limit response", zap.Error(err))
	}
}

// answer runs one request of a single or batch call and returns its response.
// It returns false for a notification that is to be left unanswered; an
// invalid request object is not a notification and is always answered.
func (s *Server) answer(ctx context.Context, t requestTime, req *Request) (*Response, bool) {
	if t.over() {
		return s.refuse(req, nil, s.timeoutError(t))
	}
	id := responseID(req.ID)
	if req.JSONRPC != "2.0" {
		countCall(s.protocol, "", false)
		return NewErrorResponse(id, NewError(InvalidRequest, "invalid jsonrpc version", nil)), true
	}
	if req.Method == "" {
		countCall(s.protocol, "", false)
		return NewErrorResponse(id, NewError(InvalidRequest, "missing method", nil)), true
	}

	result, rpcErr := s.handler.dispatchWithin(ctx, t, s.protocol, req.Method, req.Params)

	switch {
	case s.silentNotifications && req.ID == nil:
		return nil, false
	case rpcErr != nil:
		return NewErrorResponse(id, rpcErr), true
	case result == nil && s.explicitNullResult:
		return NewResponse(id, json.RawMessage("null")), true
	default:
		return NewResponse(id, result), true
	}
}

// responseID returns the value that puts a request's id into its response.
// Strings and numbers are the client's own bytes, so that a number keeps its
// digits and form. Ids of a type JSON-RPC 2.0 forbids (object, array,
// boolean) are decoded and encoded again unless a number in them is out of
// float64's range, and so is a string that is not valid UTF-8, to keep the
// response valid JSON.
func responseID(raw json.RawMessage) interface{} {
	if len(raw) == 0 {
		return nil
	}
	switch {
	case raw[0] == '{', raw[0] == '[', raw[0] == 't', raw[0] == 'f', !utf8.Valid(raw):
		var id interface{}
		if err := json.Unmarshal(raw, &id); err != nil {
			return raw // a number inside is out of float64's range
		}
		return id
	}
	return raw
}

// writeResponse writes one JSON-RPC response; errors are 200 OK too.
func (s *Server) writeResponse(w http.ResponseWriter, resp *Response) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		s.logger.Error("failed to encode response", zap.Error(err))
	}
}

// writeErrorResponse writes an error JSON-RPC response
func (s *Server) writeErrorResponse(w http.ResponseWriter, id interface{}, rpcErr *Error) {
	s.writeResponse(w, NewErrorResponse(id, rpcErr))
}

// HandleMethodDirect directly handles a method call (for testing)
func (s *Server) HandleMethodDirect(ctx context.Context, method string, params json.RawMessage) (interface{}, *Error) {
	return s.handler.HandleMethod(ctx, method, params)
}

// SetNotificationService sets the notification service for JSON-RPC handlers
func (s *Server) SetNotificationService(service notifications.Service) {
	s.handler.SetNotificationService(service)
}

// SetMaxOffset sets the largest list offset a request may give (api.max_offset;
// 0: no limit). A request over it is answered with -32602 before the store is
// read. Call it before the server serves requests.
func (s *Server) SetMaxOffset(n int) { s.handler.maxOffset = n }

// SetStatisticGate sets the gate the calls of statistic methods pass; nil
// means no limit. Call it before the server serves requests.
func (s *Server) SetStatisticGate(g *middleware.StatisticGate) { s.handler.statistics = g }

// Statistics returns every method the server serves in protocol p and whether
// it is a statistic.
func (s *Server) Statistics(p Protocol) map[string]bool {
	out := map[string]bool{}
	for name, spec := range s.handler.methods(p).registry {
		out[name] = spec.Statistic
	}
	return out
}

// SetMaxExecutionTime sets how long the calls of one HTTP request may take
// together (api.jsonrpc.max_execution_time; 0: no limit). Call it before the
// server serves requests.
func (s *Server) SetMaxExecutionTime(d time.Duration) { s.handler.maxTime = d }
