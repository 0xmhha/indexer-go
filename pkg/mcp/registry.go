package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Principal is who a call is for. A transport sets it: a stdio process has one
// fixed local principal.
type Principal struct {
	Label  string
	Scopes []string
}

// ToolSpec describes a tool. Every tool of this server reads only, so the
// annotations are the server's and not the tool's.
type ToolSpec struct {
	// Name is A-Z, a-z, 0-9, _, - and ., at most 128 bytes.
	Name        string
	Title       string
	Description string
	Input       Arguments
	// Output, when set, is published as the schema of the structured result.
	Output *Schema
}

// Tool is a read-only operation an agent calls.
type Tool interface {
	Spec() ToolSpec
	// Call runs the tool with arguments Spec().Input has accepted. The result
	// encodes to a JSON object. It must return when ctx ends. The client
	// reads an error's text only if publicerror.Allowed does.
	Call(ctx context.Context, p Principal, arguments json.RawMessage) (any, error)
}

// ErrResourceNotFound is what Read returns for a resource that is not there.
var ErrResourceNotFound = errors.New("resource not found")

// ErrInvalidArguments, wrapped, is how Prompt.Get refuses the values of its
// arguments; the client reads the text of the error.
var ErrInvalidArguments = errors.New("invalid arguments")

// ResourceSpec describes a resource.
type ResourceSpec struct {
	URI         string
	Name        string
	Title       string
	Description string
	MIMEType    string
}

// Resource is a text read by its URI.
type Resource interface {
	Spec() ResourceSpec
	Read(ctx context.Context, p Principal) (string, error)
}

// TemplateSpec describes a family of resources. URITemplate has literal text
// and {name} variables, each one segment of the URI.
type TemplateSpec struct {
	URITemplate string
	Name        string
	Title       string
	Description string
	MIMEType    string
}

// ResourceTemplate reads the resources whose URI its template matches.
type ResourceTemplate interface {
	Spec() TemplateSpec
	Read(ctx context.Context, p Principal, vars map[string]string) (string, error)
}

// PromptArgument is one argument of a prompt.
type PromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// PromptSpec describes a prompt.
type PromptSpec struct {
	Name        string
	Title       string
	Description string
	Arguments   []PromptArgument
}

// Role is who says a message of a prompt.
type Role string

// The roles of a prompt message.
const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// PromptMessage is one text message of a prompt.
type PromptMessage struct {
	Role Role
	Text string
}

// Prompt is a template the client asks for by name.
type Prompt interface {
	Spec() PromptSpec
	// Get builds the messages; args holds the declared arguments given.
	Get(ctx context.Context, p Principal, args map[string]string) ([]PromptMessage, error)
}

var (
	toolName     = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)
	templateName = regexp.MustCompile(`\{[A-Za-z0-9_]+\}`)
)

type registeredTool struct {
	spec ToolSpec
	tool Tool
}

type registeredTemplate struct {
	spec     TemplateSpec
	template ResourceTemplate
	uri      *regexp.Regexp
	vars     []string
}

// registry holds what a server serves, sorted by name or URI. It does not
// change after New.
type registry struct {
	tools     []registeredTool
	resources []Resource
	templates []registeredTemplate
	prompts   []Prompt
}

func newRegistry(cfg Config) (registry, error) {
	var r registry
	for _, t := range cfg.Tools {
		spec := t.Spec()
		if err := checkTool(spec); err != nil {
			return r, fmt.Errorf("tool %q: %w", spec.Name, err)
		}
		r.tools = append(r.tools, registeredTool{spec: spec, tool: t})
	}
	r.resources = slices.Clone(cfg.Resources)
	for _, t := range cfg.Templates {
		registered, err := compileTemplate(t)
		if err != nil {
			return r, fmt.Errorf("resource template %q: %w", t.Spec().URITemplate, err)
		}
		r.templates = append(r.templates, registered)
	}
	r.prompts = slices.Clone(cfg.Prompts)

	err := errors.Join(
		sortUnique("tool", r.tools, func(t registeredTool) string { return t.spec.Name }),
		sortUnique("resource", r.resources, func(res Resource) string { return res.Spec().URI }),
		sortUnique("resource template", r.templates, func(t registeredTemplate) string { return t.spec.URITemplate }),
		sortUnique("prompt", r.prompts, func(p Prompt) string { return p.Spec().Name }),
	)
	return r, err
}

func sortUnique[T any](kind string, items []T, key func(T) string) error {
	slices.SortFunc(items, func(a, b T) int { return cmp.Compare(key(a), key(b)) })
	for i := 1; i < len(items); i++ {
		if key(items[i-1]) == key(items[i]) {
			return fmt.Errorf("%s %q is registered twice", kind, key(items[i]))
		}
	}
	return nil
}

func checkTool(spec ToolSpec) error {
	if !toolName.MatchString(spec.Name) {
		return errors.New("not a tool name")
	}
	if spec.Input == nil {
		return errors.New("no input schema")
	}
	if s, ok := spec.Input.(*Schema); ok {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("input: %w", err)
		}
	}
	var root struct {
		Type Type `json:"type"`
	}
	if err := json.Unmarshal(spec.Input.JSONSchema(), &root); err != nil || root.Type != TypeObject {
		return errors.New("the input schema is not an object")
	}
	if spec.Output != nil {
		if spec.Output.Type != TypeObject {
			return errors.New("the output schema is not an object")
		}
		if err := spec.Output.Validate(); err != nil {
			return fmt.Errorf("output: %w", err)
		}
	}
	return nil
}

func compileTemplate(t ResourceTemplate) (registeredTemplate, error) {
	spec := t.Spec()
	out := registeredTemplate{spec: spec, template: t}
	var pattern strings.Builder
	pattern.WriteString("^")
	rest := 0
	for _, at := range templateName.FindAllStringIndex(spec.URITemplate, -1) {
		pattern.WriteString(regexp.QuoteMeta(spec.URITemplate[rest:at[0]]))
		pattern.WriteString("([^/?#]+)")
		out.vars = append(out.vars, spec.URITemplate[at[0]+1:at[1]-1])
		rest = at[1]
	}
	pattern.WriteString(regexp.QuoteMeta(spec.URITemplate[rest:]) + "$")
	if len(out.vars) == 0 || strings.ContainsAny(templateName.ReplaceAllString(spec.URITemplate, ""), "{}") {
		return out, errors.New("a template has {name} variables and no other braces")
	}
	uri, err := regexp.Compile(pattern.String())
	out.uri = uri
	return out, err
}
