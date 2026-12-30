package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/recovered"
)

// The revisions served. currentVersion requests are self-contained; the
// earlier ones are agreed on by initialize.
const (
	currentVersion = "2026-07-28"
	latestLegacy   = "2025-11-25"
	oldestLegacy   = "2025-06-18"
)

// supportedVersions are those a request can name in _meta: a client picks its
// next request's from them. The earlier revisions are only asked of initialize.
func supportedVersions() []string { return []string{currentVersion} }

const (
	metaVersion      = "io.modelcontextprotocol/protocolVersion"
	metaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	metaServerInfo   = "io.modelcontextprotocol/serverInfo"

	methodDiscover   = "server/discover"
	methodInitialize = "initialize"
	methodPing       = "ping"
	methodCancelled  = "notifications/cancelled"

	// discoverTTL is how long what server/discover says may be cached: it is
	// fixed by the build.
	discoverTTL = 3_600_000
)

// unsupportedVersion refuses a revision a request names.
func unsupportedVersion(message, requested string) *Error {
	return &Error{
		Code:    CodeUnsupportedVersion,
		Message: message,
		Data:    result{"supported": supportedVersions(), "requested": fmt.Sprintf("%.64s", requested)},
	}
}

// Reply is the answer to one message.
type Reply struct {
	// Data is one line of JSON, nil for a message nothing answers.
	Data []byte
	// Code is the protocol error of the answer, 0 for a result. A transport
	// chooses its status by it.
	Code Code
	// RetryAfter is the seconds to wait after a CodeLimitExceeded.
	RetryAfter int

	// envelope marks a request refused before its method ran, and toolError
	// a tool result that says the call failed.
	envelope, toolError bool
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  *result         `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// ptr keeps an empty result, which a bare map with omitempty would drop.
func ptr(r result) *result { return &r }

// Handle answers one message for p. initialized says whether the initialize
// handshake of the earlier revisions has been answered on this connection; a
// transport without connections, which learns the revision elsewhere, passes
// true for them.
func (s *Server) Handle(ctx context.Context, p Principal, m *Message, initialized bool) Reply {
	switch {
	case m.silent:
		return Reply{}
	case m.failure != nil:
		return s.refuse(m.id, m.failure)
	}
	var reply Reply
	err := recovered.Call(func() error {
		if _, current := m.ProtocolVersion(); current {
			reply = s.current(ctx, p, m)
		} else {
			reply = s.legacy(ctx, p, m, initialized)
		}
		return nil
	})
	if err != nil {
		s.logger.Error("MCP: panic answering a message", zap.String("method", m.Method), zap.Error(err), recovered.Stack(err))
		return s.refuse(m.id, internalError())
	}
	return reply
}

// refuse answers id with an error. An id that cannot be told is left out: the
// protocol has no null id.
func (s *Server) refuse(id json.RawMessage, failure *Error) Reply {
	data, err := encode(response{JSONRPC: jsonrpcVersion, ID: id, Error: failure})
	if err != nil {
		s.logger.Error("MCP: cannot encode an error", zap.Error(err))
		data = []byte(`{"jsonrpc":"2.0","error":{"code":-32603,"message":"internal error"}}`)
	}
	return Reply{Data: data, Code: failure.Code, RetryAfter: failure.retryAfter, envelope: failure.envelope}
}

// refuseEnvelope is refuse for a request whose method never ran.
func (s *Server) refuseEnvelope(id json.RawMessage, failure *Error) Reply {
	failure.envelope = true
	return s.refuse(id, failure)
}

// answer encodes a result within the size of an answer. A larger one is
// refused whole, never cut; wrap adds what the era adds to a result.
func (s *Server) answer(m *Message, out result, wrap func(result) result) Reply {
	toolError := out["isError"] == true
	data, err := encode(response{JSONRPC: jsonrpcVersion, ID: m.id, Result: ptr(wrap(out))})
	if err != nil {
		s.logger.Error("MCP: cannot encode a result", zap.String("method", m.Method), zap.Error(err))
		return s.refuse(m.id, internalError())
	}
	if len(data) <= s.limits.MaxAnswerBytes || !reachesBackend(m.Method) {
		return Reply{Data: data, toolError: toolError}
	}
	tooLarge := fmt.Sprintf("the answer is larger than %d bytes; ask for less", s.limits.MaxAnswerBytes)
	if m.Method != methodToolsCall {
		return s.refuse(m.id, &Error{Code: CodeInternal, Message: tooLarge})
	}
	data, err = encode(response{JSONRPC: jsonrpcVersion, ID: m.id, Result: ptr(wrap(toolResult(tooLarge, nil)))})
	if err != nil {
		return s.refuse(m.id, internalError())
	}
	return Reply{Data: data, toolError: true}
}

func (s *Server) capabilities() result {
	return result{"tools": result{}, "resources": result{}, "prompts": result{}}
}

func (s *Server) info() result { return result{"name": s.name, "version": s.version} }

// current is the adapter of 2026-07-28: each request names its revision and
// the client's capabilities, and each result says how long it may be cached.
func (s *Server) current(ctx context.Context, p Principal, m *Message) Reply {
	version, _ := m.ProtocolVersion()
	if _, isString := m.meta()[metaVersion].(string); !isString {
		return s.refuseEnvelope(m.id, invalidParams("_meta "+metaVersion+" must be a string"))
	}
	if version != currentVersion {
		return s.refuse(m.id, unsupportedVersion(
			"unsupported protocol version; "+latestLegacy+" and "+oldestLegacy+" start with initialize", version))
	}
	if _, ok := m.meta()[metaCapabilities].(map[string]any); !ok {
		return s.refuseEnvelope(m.id, invalidParams("_meta "+metaCapabilities+" must be an object"))
	}

	var (
		out     result
		failure *Error
	)
	if m.Method == methodDiscover {
		out = described(result{
			"supportedVersions": supportedVersions(),
			"capabilities":      s.capabilities(),
			"ttlMs":             discoverTTL,
			"cacheScope":        "public",
		}, "instructions", s.instructions)
	} else if out, failure = s.dispatch(ctx, p, m.Method, m.params); failure != nil {
		return s.refuse(m.id, failure)
	}
	return s.answer(m, out, func(out result) result {
		out["resultType"] = "complete"
		s.identify(out)
		switch m.Method {
		case methodToolsList, methodResourcesList, methodTemplatesList, methodResourcesRead, methodPromptsList:
			// What a principal reads is its own, and may change at once.
			out["ttlMs"], out["cacheScope"] = 0, "private"
		}
		return out
	})
}

// identify names the server in the _meta of a result, keeping what is there.
func (s *Server) identify(out result) {
	meta := result{metaServerInfo: s.info()}
	if given, ok := out["_meta"].(result); ok {
		maps.Copy(meta, given)
	}
	out["_meta"] = meta
}

// legacy is the adapter of 2025-11-25 and 2025-06-18.
func (s *Server) legacy(ctx context.Context, p Principal, m *Message, initialized bool) Reply {
	asIs := func(out result) result { return out }
	switch {
	case m.Method == methodInitialize:
		asked, ok := m.params["protocolVersion"].(string)
		if !ok {
			return s.refuse(m.id, invalidParams("protocolVersion must be a string"))
		}
		if !slices.Contains([]string{latestLegacy, oldestLegacy}, asked) {
			asked = latestLegacy
		}
		return s.answer(m, described(result{
			"protocolVersion": asked,
			"capabilities":    s.capabilities(),
			"serverInfo":      s.info(),
		}, "instructions", s.instructions), asIs)
	case m.Method == methodPing:
		return s.answer(m, result{}, asIs)
	case !initialized:
		return s.refuseEnvelope(m.id, invalidParams("a request names its revision in _meta "+metaVersion+
			", or follows initialize"))
	}
	out, failure := s.dispatch(ctx, p, m.Method, m.params)
	if failure != nil {
		if failure.missingResource {
			failure.Code = codeResourceNotFound
		}
		return s.refuse(m.id, failure)
	}
	return s.answer(m, out, asIs)
}
