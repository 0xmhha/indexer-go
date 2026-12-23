package jsonrpc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// Every method a Handler serves is in its registry: the built-in ones and
// those registered by packages outside the API, such as chain-specific code
// under x/<chain>/.

// MethodDeps is what a registered method receives.
type MethodDeps struct {
	Storage port.QueryStore
	Logger  *zap.Logger
}

// MethodFunc serves one JSON-RPC method.
type MethodFunc func(ctx context.Context, d MethodDeps, params json.RawMessage) (interface{}, *Error)

var (
	extensionsMu sync.RWMutex
	extensions   = map[string]Spec{}
)

// RegisterSpec adds a method with its description. Register before the
// server is built (in init): a handler serves what was registered when it was
// made. These are wiring bugs and panic: a name registered twice, an unknown
// access, param structure or scope, a name beginning with "rpc.", which is
// reserved, and a notification_ name with another
// scope than its own.
func RegisterSpec(spec Spec) {
	if spec.Name == "" || spec.Handler == nil {
		panic(fmt.Sprintf("jsonrpc: method %q needs a name and a handler", spec.Name))
	}
	if strings.HasPrefix(spec.Name, reservedPrefix) {
		panic(fmt.Sprintf("jsonrpc: method %q: names beginning with %q are reserved", spec.Name, reservedPrefix))
	}
	switch spec.Access {
	case "", AccessRead, AccessMutate:
	default:
		panic(fmt.Sprintf("jsonrpc: method %q has unknown access %q", spec.Name, spec.Access))
	}
	switch spec.ParamStructure {
	case "", ParamsByName, ParamsByPosition, ParamsEither, ParamsNone:
	default:
		panic(fmt.Sprintf("jsonrpc: method %q has unknown param structure %q", spec.Name, spec.ParamStructure))
	}
	// No key could hold a misspelt scope.
	if spec.Scope != "" {
		if _, err := middleware.ParseScope(string(spec.Scope)); err != nil {
			panic(fmt.Sprintf("jsonrpc: method %q: %v", spec.Name, err))
		}
	}
	if strings.HasPrefix(spec.Name, notificationPrefix) && spec.Scope != "" && spec.Scope != middleware.ScopeNotifyWrite {
		panic(fmt.Sprintf("jsonrpc: method %q needs scope %s and cannot take %q", spec.Name, middleware.ScopeNotifyWrite, spec.Scope))
	}
	if err := checkDescription(spec); err != nil {
		panic(fmt.Sprintf("jsonrpc: method %q: %v", spec.Name, err))
	}
	extensionsMu.Lock()
	defer extensionsMu.Unlock()
	if _, dup := extensions[spec.Name]; dup {
		panic(fmt.Sprintf("jsonrpc: method %q registered twice", spec.Name))
	}
	extensions[spec.Name] = spec
}

// RegisterMethod adds a query without a description.
func RegisterMethod(name string, fn MethodFunc) {
	RegisterSpec(Spec{Name: name, Access: AccessRead, Handler: fn})
}

// RegisterMutationMethod opts a custom method out of read snapshots. Existing
// registered methods are queries; writes must declare this boundary explicitly.
func RegisterMutationMethod(name string, fn MethodFunc) {
	RegisterSpec(Spec{Name: name, Access: AccessMutate, Handler: fn})
}

// builtinSpecs returns the methods of this package.
func builtinSpecs() []Spec {
	return slices.Concat(
		coreSpecs(),
		executionSpecs(),
		executionCallSpecs(),
		historicalSpecs(),
		addressSpecs(),
		logSpecs(),
		filterSpecs(),
		abiSpecs(),
		setCodeSpecs(),
		notificationSpecs(),
	)
}

// newRegistry returns the methods a handler serves by name. A name taken
// twice, by the tables or by an extension, panics.
func newRegistry() map[string]*Spec {
	registry := map[string]*Spec{}
	add := func(spec Spec) {
		if _, dup := registry[spec.Name]; dup {
			panic(fmt.Sprintf("jsonrpc: method %q is built in and registered again", spec.Name))
		}
		registry[spec.Name] = &spec
	}
	for _, spec := range builtinSpecs() {
		add(spec)
	}

	extensionsMu.RLock()
	defer extensionsMu.RUnlock()
	for _, name := range slices.Sorted(maps.Keys(extensions)) {
		spec := extensions[name]
		if strings.HasPrefix(name, notificationPrefix) {
			spec.Scope, spec.ScopeSubject, spec.NoSnapshot = middleware.ScopeNotifyWrite, notificationSubject, true
		}
		add(spec)
	}
	return registry
}
