package mcp

// The Streamable HTTP transport, framing only: one message a POST, one JSON
// object back. There are no sessions and no event streams, so Mcp-Session-Id
// and Last-Event-ID are neither read nor sent. Who may call is the caller's
// business: ServeHTTPAs takes a principal that is already authenticated.

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The request headers of the transport.
const (
	HeaderProtocolVersion = "MCP-Protocol-Version"
	HeaderMethod          = "Mcp-Method"
	HeaderName            = "Mcp-Name"
)

const (
	contentTypeJSON = "application/json"

	// base64Prefix and base64Suffix mark an encoded header value.
	base64Prefix = "=?base64?"
	base64Suffix = "?="

	// writeMargin is the time to write an answer after its call.
	writeMargin = 10 * time.Second
)

// ServeHTTPAs answers one HTTP request of the principal p.
func (s *Server) ServeHTTPAs(w http.ResponseWriter, r *http.Request, p Principal) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		s.refuseHTTP(w, http.StatusMethodNotAllowed, refusedMethod, nil, invalidRequest("invalid request: this endpoint takes POST only"))
		return
	}
	if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != contentTypeJSON {
		s.refuseHTTP(w, http.StatusUnsupportedMediaType, refusedContentType, nil,
			invalidRequest("invalid request: Content-Type must be "+contentTypeJSON))
		return
	}
	if !acceptsJSON(r.Header.Values("Accept")) {
		s.refuseHTTP(w, http.StatusNotAcceptable, refusedAccept, nil,
			invalidRequest("invalid request: Accept must allow "+contentTypeJSON))
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(s.limits.MaxLineBytes)))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.refuseHTTP(w, http.StatusRequestEntityTooLarge, refusedSize, nil,
				invalidRequest("invalid request: a message is at most "+strconv.Itoa(s.limits.MaxLineBytes)+" bytes"))
			return
		}
		s.refuseHTTP(w, http.StatusBadRequest, refusedBody, nil, invalidRequest("invalid request: the body cannot be read"))
		return
	}

	m := ParseMessage(body)
	if m.failure != nil {
		s.refuseHTTP(w, http.StatusBadRequest, refusedMessage, m.id, m.failure)
		return
	}
	initialized, reason, failure := checkHeaders(r.Header, m)
	if failure != nil {
		s.refuseHTTP(w, http.StatusBadRequest, reason, m.id, failure)
		return
	}
	if m.silent {
		// A notification asks for nothing, and there is no connection whose
		// calls it could cancel.
		countRequest(m.Method, "accepted")
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if reachesBackend(m.Method) {
		// The write timeout of the server counts from the request, and must
		// not cut the answer of a call that is within its time. A writer
		// that has no deadline has none to move.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.limits.CallTimeout + writeMargin))
	}
	reply := s.Handle(r.Context(), p, m, initialized)
	outcome := "ok"
	switch {
	case reply.Code != 0:
		outcome = "error"
	case reply.toolError:
		outcome = "tool_error"
	}
	countRequest(m.Method, outcome)
	_, current := m.ProtocolVersion()
	status := httpStatus(reply, current)
	if reply.Code == CodeLimitExceeded {
		w.Header().Set("Retry-After", strconv.Itoa(reply.RetryAfter))
	}
	writeHTTP(w, status, reply.Data)
}

// httpStatus is the status of an answer. An error of a method that ran is an
// answer like any other; the statuses below are those the specification gives
// a request that is refused.
func httpStatus(reply Reply, current bool) int {
	switch {
	case reply.Code == CodeLimitExceeded:
		return http.StatusTooManyRequests
	case reply.envelope, reply.Code == CodeUnsupportedVersion:
		return http.StatusBadRequest
	case current && reply.Code == CodeMethodNotFound:
		// The earlier revisions use 404 for a session that ended.
		return http.StatusNotFound
	}
	return http.StatusOK
}

// RefuseHTTP answers a request the server that authenticates refuses, before
// it reaches a Server, with an error that names no request. reason is one of
// the Refused constants.
func RefuseHTTP(w http.ResponseWriter, status int, reason, message string) {
	countRefusal(reason)
	data, err := encode(response{JSONRPC: jsonrpcVersion, Error: invalidRequest(message)})
	if err != nil {
		data = nil
	}
	w.Header().Set("Cache-Control", "no-store")
	writeHTTP(w, status, data)
}

// refuseHTTP answers a request that did not reach the server with an error.
func (s *Server) refuseHTTP(w http.ResponseWriter, status int, reason string, id []byte, failure *Error) {
	countRefusal(reason)
	writeHTTP(w, status, s.refuse(id, failure).Data)
}

// writeHTTP writes a JSON answer. A failed write is a client that left.
func writeHTTP(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", contentTypeJSON)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// acceptsJSON reports whether the Accept headers allow a JSON answer. Without
// the header every type is accepted. The most specific range that covers
// application/json decides, and one of quality 0 excludes it.
func acceptsJSON(headers []string) bool {
	if len(headers) == 0 {
		return true
	}
	best, allowed := 0, false
	for _, header := range headers {
		for _, part := range strings.Split(header, ",") {
			kind, params, err := mime.ParseMediaType(part)
			if err != nil {
				continue
			}
			specific := slices.Index([]string{"*/*", "application/*", contentTypeJSON}, kind) + 1
			if specific == 0 || specific < best {
				continue
			}
			q, err := strconv.ParseFloat(params["q"], 64)
			ok := err != nil || q > 0
			allowed = ok || (specific == best && allowed)
			best = specific
		}
	}
	return allowed
}

func headerMismatch(message string) *Error {
	return &Error{Code: CodeHeaderMismatch, Message: "header mismatch: " + message}
}

// oneHeader returns the only value of a header. Two values are refused: a
// proxy and this server could each read another one. A value holds visible
// ASCII, spaces and tabs only.
func oneHeader(h http.Header, name string) (value string, present bool, failure *Error) {
	values := h.Values(name)
	switch {
	case len(values) == 0:
		return "", false, nil
	case len(values) > 1:
		return "", true, headerMismatch(name + " is given more than once")
	}
	for i := 0; i < len(values[0]); i++ {
		if c := values[0][i]; c != '\t' && (c < ' ' || c > '~') {
			return "", true, headerMismatch(name + " has a character a header may not hold")
		}
	}
	return values[0], true, nil
}

// decodeHeaderValue undoes the Base64 form of a header value. A value that is
// not wholly marked as encoded is itself.
func decodeHeaderValue(value string) (string, bool) {
	encoded, ok := strings.CutPrefix(value, base64Prefix)
	if !ok {
		return value, true
	}
	encoded, ok = strings.CutSuffix(encoded, base64Suffix)
	if !ok {
		return value, true
	}
	// The decoder skips line breaks, which the form does not have.
	if strings.ContainsAny(encoded, "\r\n") {
		return "", false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || !utf8.Valid(data) {
		return "", false
	}
	return string(data), true
}

// checkHeaders compares the headers of a POST with its body and tells the
// revision of a request that names none in its body. initialized is what
// Server.Handle is given for such a request; reason counts a refusal.
func checkHeaders(h http.Header, m *Message) (initialized bool, reason string, failure *Error) {
	header, present, failure := oneHeader(h, HeaderProtocolVersion)
	if failure != nil {
		return false, refusedHeaders, failure
	}
	version, current := m.ProtocolVersion()
	if !current {
		switch {
		case !present && m.Method == methodInitialize:
			return false, "", nil
		case !present:
			return false, refusedHeaders, headerMismatch(HeaderProtocolVersion + " is required")
		case header == latestLegacy || header == oldestLegacy:
			return true, "", nil
		case header == currentVersion:
			// Every message of the current revision names it in _meta.
			return false, refusedHeaders, headerMismatch("_meta " + metaVersion + " is required with this " + HeaderProtocolVersion)
		}
		return false, refusedVersion, unsupportedVersion("unsupported protocol version in "+HeaderProtocolVersion, header)
	}
	if !present || header != version {
		return false, refusedHeaders, headerMismatch(HeaderProtocolVersion + " does not match _meta " + metaVersion)
	}
	if m.silent {
		// The specification defines no headers of a notification.
		return false, "", nil
	}
	method, present, failure := oneHeader(h, HeaderMethod)
	if failure != nil {
		return false, refusedHeaders, failure
	}
	if !present || method != m.Method {
		return false, refusedHeaders, headerMismatch(HeaderMethod + " does not match the method")
	}
	// Mcp-Name is required of the methods that name a tool, a resource or a
	// prompt, which are those that reach a backend.
	if !reachesBackend(m.Method) {
		return false, "", nil
	}
	name, present, failure := oneHeader(h, HeaderName)
	if failure != nil {
		return false, refusedHeaders, failure
	}
	decoded, ok := decodeHeaderValue(name)
	if !present || !ok || decoded != m.Name() {
		return false, refusedHeaders, headerMismatch(HeaderName + " does not match params.name or params.uri")
	}
	return false, "", nil
}
