package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/internal/recovered"
)

// Defaults and upper bounds of Limits. A configured value above its upper
// bound is lowered to it.
const (
	defaultLineBytes     = 1 << 20
	maxAnswerBytes       = 64 << 10
	defaultCallTimeout   = 10 * time.Second
	maxCallTimeout       = time.Minute
	defaultConcurrent    = 4
	defaultPending       = 32
	defaultShutdownGrace = 2 * time.Second

	maxEchoedURI      = 1024
	maxPromptArgument = 1024
)

// Limits bounds what a server does for its clients. A zero field takes its
// default.
type Limits struct {
	// MaxLineBytes is the most bytes of one message read (1 MiB).
	MaxLineBytes int
	// MaxAnswerBytes is the most bytes of one answer (64 KiB, the upper
	// bound). Lists, fixed by the build, are not held to it.
	MaxAnswerBytes int
	// CallTimeout is the time of one call, waiting included (10s, at most a
	// minute). A transport may give a shorter context.
	CallTimeout time.Duration
	// MaxConcurrent is how many calls run at once (4); further ones wait.
	MaxConcurrent int
	// MaxPending is how many calls of one stdio connection may be running or
	// waiting (32); further ones are refused.
	MaxPending int
	// ShutdownGrace is how long stdio waits, at its end, for calls to return
	// and for the output to be taken (2s each).
	ShutdownGrace time.Duration
}

func orDefault[T int | time.Duration](v, fallback T) T {
	if v <= 0 {
		return fallback
	}
	return v
}

func (l Limits) withDefaults() Limits {
	return Limits{
		MaxLineBytes:   orDefault(l.MaxLineBytes, defaultLineBytes),
		MaxAnswerBytes: min(orDefault(l.MaxAnswerBytes, maxAnswerBytes), maxAnswerBytes),
		CallTimeout:    min(orDefault(l.CallTimeout, defaultCallTimeout), maxCallTimeout),
		MaxConcurrent:  orDefault(l.MaxConcurrent, defaultConcurrent),
		MaxPending:     orDefault(l.MaxPending, defaultPending),
		ShutdownGrace:  orDefault(l.ShutdownGrace, defaultShutdownGrace),
	}
}

// Config is what a server is built with.
type Config struct {
	// Name and Version are the server info clients are told.
	Name, Version string
	// Instructions, when set, tell an agent how to use the server.
	Instructions string
	Tools        []Tool
	Resources    []Resource
	Templates    []ResourceTemplate
	Prompts      []Prompt
	Limits       Limits
	// Quota, when set, bounds the calls of each principal.
	Quota Quota
	// Logger receives the causes of failures; nil logs nothing.
	Logger *zap.Logger
}

// Server answers MCP messages. It is safe for concurrent use.
type Server struct {
	name, version, instructions string
	limits                      Limits
	logger                      *zap.Logger
	registry                    registry
	slots                       chan struct{}
	quota                       Quota
}

// New returns a server of what cfg registers.
func New(cfg Config) (*Server, error) {
	r, err := newRegistry(cfg)
	if err != nil {
		return nil, fmt.Errorf("mcp: %w", err)
	}
	logger := cfg.Logger
	if logger == nil {
		logger = zap.NewNop()
	}
	limits := cfg.Limits.withDefaults()
	return &Server{
		name: cfg.Name, version: cfg.Version, instructions: cfg.Instructions,
		limits: limits, logger: logger, registry: r,
		slots: make(chan struct{}, limits.MaxConcurrent),
		quota: cfg.Quota,
	}, nil
}

// The methods every revision has. This dispatcher knows no revision: what the
// envelope of one adds or changes is in era.go.
const (
	methodToolsList     = "tools/list"
	methodToolsCall     = "tools/call"
	methodResourcesList = "resources/list"
	methodTemplatesList = "resources/templates/list"
	methodResourcesRead = "resources/read"
	methodPromptsList   = "prompts/list"
	methodPromptsGet    = "prompts/get"
)

type result = map[string]any

// reachesBackend reports whether a method runs code of the registries, which
// takes time and a slot.
func reachesBackend(method string) bool {
	switch method {
	case methodToolsCall, methodResourcesRead, methodPromptsGet:
		return true
	}
	return false
}

func internalError() *Error {
	return &Error{Code: CodeInternal, Message: publicerror.Internal}
}

// dispatch runs one method for p.
func (s *Server) dispatch(ctx context.Context, p Principal, method string, params map[string]any) (result, *Error) {
	switch method {
	case methodToolsList:
		return list(params, "tools", s.registry.tools, describeTool)
	case methodResourcesList:
		return list(params, "resources", s.registry.resources, describeResource)
	case methodTemplatesList:
		return list(params, "resourceTemplates", s.registry.templates, describeTemplate)
	case methodPromptsList:
		return list(params, "prompts", s.registry.prompts, describePrompt)
	}
	if !reachesBackend(method) {
		return nil, &Error{Code: CodeMethodNotFound, Message: "method not found"}
	}
	if s.quota != nil {
		release, refused := s.quota.Admit(p.Label)
		if refused != nil {
			return overQuota(method, *refused)
		}
		defer release()
	}
	ctx, cancel := context.WithTimeout(ctx, s.limits.CallTimeout)
	defer cancel()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		const busy = "the server is busy; try again"
		if method == methodToolsCall {
			return toolResult(busy, nil), nil
		}
		return nil, &Error{Code: CodeInternal, Message: busy}
	}
	switch method {
	case methodToolsCall:
		return s.callTool(ctx, p, params)
	case methodResourcesRead:
		return s.readResource(ctx, p, params)
	default:
		return s.getPrompt(ctx, p, params)
	}
}

// overQuota answers a refused call: a tool call with a failed result, which
// the agent reads, and the other methods, whose results have no error form,
// with an error.
func overQuota(method string, r Refusal) (result, *Error) {
	countRefusal(refusedQuota + r.Limit)
	if method == methodToolsCall {
		// Text only: structured content would have to match the output
		// schema of the tool.
		return toolResult(r.text(), nil), nil
	}
	return nil, &Error{Code: CodeLimitExceeded, Message: r.text(), Data: r.data(), retryAfter: r.seconds()}
}

// list answers a list method. The lists are whole, so no cursor was ever
// given out.
func list[T any](params map[string]any, key string, items []T, describe func(T) result) (result, *Error) {
	if _, ok := params["cursor"]; ok {
		return nil, invalidParams("invalid cursor")
	}
	out := make([]result, 0, len(items))
	for _, item := range items {
		out = append(out, describe(item))
	}
	return result{key: out}, nil
}

// described adds the fields that are set.
func described(out result, fields ...string) result {
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i+1] != "" {
			out[fields[i]] = fields[i+1]
		}
	}
	return out
}

func describeTool(t registeredTool) result {
	out := described(result{
		"name":        t.spec.Name,
		"inputSchema": t.spec.Input.JSONSchema(),
		"annotations": result{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	}, "title", t.spec.Title, "description", t.spec.Description)
	if t.spec.Output != nil {
		out["outputSchema"] = t.spec.Output.JSONSchema()
	}
	return out
}

func describeResource(r Resource) result {
	spec := r.Spec()
	return described(result{"uri": spec.URI, "name": spec.Name},
		"title", spec.Title, "description", spec.Description, "mimeType", spec.MIMEType)
}

func describeTemplate(t registeredTemplate) result {
	return described(result{"uriTemplate": t.spec.URITemplate, "name": t.spec.Name},
		"title", t.spec.Title, "description", t.spec.Description, "mimeType", t.spec.MIMEType)
}

func describePrompt(p Prompt) result {
	spec := p.Spec()
	out := described(result{"name": spec.Name}, "title", spec.Title, "description", spec.Description)
	if len(spec.Arguments) > 0 {
		out["arguments"] = spec.Arguments
	}
	return out
}

// toolResult is the answer of a tool call: text for every client, and the
// object itself when the call succeeded.
func toolResult(text string, structured []byte) result {
	out := result{"content": []result{{"type": "text", "text": text}}}
	if structured == nil {
		out["isError"] = true
	} else {
		out["structuredContent"] = json.RawMessage(structured)
	}
	return out
}

func (s *Server) callTool(ctx context.Context, p Principal, params map[string]any) (result, *Error) {
	name, _ := params["name"].(string)
	var found *registeredTool
	for i := range s.registry.tools {
		if s.registry.tools[i].spec.Name == name {
			found = &s.registry.tools[i]
		}
	}
	if found == nil {
		return nil, invalidParams("unknown tool")
	}
	arguments, given := params["arguments"]
	if !given {
		arguments = map[string]any{}
	}
	if _, ok := arguments.(map[string]any); !ok {
		return toolResult("invalid arguments: must be an object", nil), nil
	}
	raw, err := encode(arguments)
	if err != nil {
		s.logger.Error("MCP: cannot encode arguments", zap.String("tool", name), zap.Error(err))
		return nil, internalError()
	}

	var value any
	err = recovered.Call(func() (err error) {
		if refused := found.spec.Input.Check(raw); refused != nil {
			value = toolResult("invalid arguments: "+publicerror.Text(refused), nil)
			return nil
		}
		structured, err := found.tool.Call(ctx, p, raw)
		if err != nil {
			return err
		}
		data, err := encode(structured)
		if err != nil || len(data) == 0 || data[0] != '{' {
			return fmt.Errorf("the result of the tool is not a JSON object: %T: %w", structured, errors.Join(err, errWrongAnswer))
		}
		value = toolResult(string(data), data)
		return nil
	})
	if err == nil {
		out, _ := value.(result)
		return out, nil
	}
	text, failure := s.failed(ctx, "tool", name, err)
	if failure != nil {
		return nil, failure
	}
	return toolResult(text, nil), nil
}

// errWrongAnswer marks a backend that answered what it may not. It is a defect
// of the server, not something a client is told about.
var errWrongAnswer = &Error{Code: CodeInternal, Message: publicerror.Internal}

// failed logs the failure of a call once and returns what its client reads, or
// the protocol error of a failure that is the server's own defect.
func (s *Server) failed(ctx context.Context, kind, name string, err error) (string, *Error) {
	fields := []zap.Field{zap.String(kind, name), zap.Error(publicerror.Log(err))}
	var panicked *recovered.PanicError
	switch {
	case errors.As(err, &panicked):
		s.logger.Error("MCP: panic in a call", append(fields, recovered.Stack(err))...)
		return "", internalError()
	case errors.Is(err, errWrongAnswer):
		s.logger.Error("MCP: call failed", fields...)
		return "", internalError()
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		s.logger.Warn("MCP: call over its time limit", fields...)
		return "the call exceeded its time limit", nil
	case ctx.Err() != nil || publicerror.Allowed(err):
		// Canceled by the client, or about what the client asked for.
		s.logger.Debug("MCP: call refused", fields...)
	default:
		s.logger.Error("MCP: call failed", fields...)
	}
	return publicerror.Text(err), nil
}

// protocolFailure is failed for the methods whose result has no error form.
func (s *Server) protocolFailure(ctx context.Context, kind, name string, err error) *Error {
	text, failure := s.failed(ctx, kind, name, err)
	if failure != nil {
		return failure
	}
	return &Error{Code: CodeInternal, Message: text}
}

// lookup finds what reads uri.
func (s *Server) lookup(uri string) (mimeType string, read func(context.Context, Principal) (string, error)) {
	for _, r := range s.registry.resources {
		if spec := r.Spec(); spec.URI == uri {
			return spec.MIMEType, r.Read
		}
	}
	for _, t := range s.registry.templates {
		match := t.uri.FindStringSubmatch(uri)
		if match == nil {
			continue
		}
		vars := make(map[string]string, len(t.vars))
		for i, name := range t.vars {
			vars[name] = match[i+1]
		}
		return t.spec.MIMEType, func(ctx context.Context, p Principal) (string, error) {
			return t.template.Read(ctx, p, vars)
		}
	}
	return "", nil
}

func (s *Server) readResource(ctx context.Context, p Principal, params map[string]any) (result, *Error) {
	uri, ok := params["uri"].(string)
	if !ok {
		return nil, invalidParams("uri must be a string")
	}
	missing := &Error{Code: CodeInvalidParams, Message: ErrResourceNotFound.Error(), missingResource: true}
	// An error has no size cap, so it repeats only a uri of ordinary length.
	if len(uri) <= maxEchoedURI {
		missing.Data = result{"uri": uri}
	}
	mimeType, read := s.lookup(uri)
	if read == nil {
		return nil, missing
	}
	var text string
	err := recovered.Call(func() (err error) {
		text, err = read(ctx, p)
		return err
	})
	switch {
	case errors.Is(err, ErrResourceNotFound):
		return nil, missing
	case err != nil:
		return nil, s.protocolFailure(ctx, "resource", uri, err)
	}
	return result{"contents": []result{described(result{"uri": uri, "text": text}, "mimeType", mimeType)}}, nil
}

// promptArguments reads the arguments of a prompt: strings, only the declared
// ones, with the required ones present.
func promptArguments(spec PromptSpec, given any) (map[string]string, *Error) {
	object, ok := given.(map[string]any)
	if !ok && given != nil {
		return nil, invalidParams("arguments must be an object of strings")
	}
	out := make(map[string]string, len(object))
	var names []string
	for _, a := range spec.Arguments {
		names = append(names, a.Name)
		v, ok := object[a.Name]
		if !ok {
			if a.Required {
				return nil, invalidParams("missing argument " + a.Name)
			}
			continue
		}
		text, ok := v.(string)
		if !ok || utf8.RuneCountInString(text) > maxPromptArgument {
			return nil, invalidParams(fmt.Sprintf("argument %s must be a string of at most %d characters", a.Name, maxPromptArgument))
		}
		out[a.Name] = text
	}
	if len(out) != len(object) {
		return nil, invalidParams("the arguments of this prompt are: " + strings.Join(names, ", "))
	}
	return out, nil
}

func (s *Server) getPrompt(ctx context.Context, p Principal, params map[string]any) (result, *Error) {
	name, _ := params["name"].(string)
	var prompt Prompt
	var spec PromptSpec
	for _, candidate := range s.registry.prompts {
		if c := candidate.Spec(); c.Name == name {
			prompt, spec = candidate, c
		}
	}
	if prompt == nil {
		return nil, invalidParams("unknown prompt")
	}
	args, failure := promptArguments(spec, params["arguments"])
	if failure != nil {
		return nil, failure
	}
	var messages []PromptMessage
	err := recovered.Call(func() (err error) {
		messages, err = prompt.Get(ctx, p, args)
		return err
	})
	if errors.Is(err, ErrInvalidArguments) {
		return nil, invalidParams(publicerror.Text(err))
	}
	if err != nil {
		return nil, s.protocolFailure(ctx, "prompt", name, err)
	}
	out := make([]result, 0, len(messages))
	for _, m := range messages {
		if m.Role != RoleUser && m.Role != RoleAssistant {
			return nil, s.protocolFailure(ctx, "prompt", name, fmt.Errorf("a message has the role %q: %w", m.Role, errWrongAnswer))
		}
		out = append(out, result{"role": m.Role, "content": result{"type": "text", "text": m.Text}})
	}
	return described(result{"messages": out}, "description", spec.Description), nil
}
