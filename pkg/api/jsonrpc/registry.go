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
	extensions   = map[string][]Spec{}
)

// RegisterSpec adds a method with its description. Register before the
// server is built (in init): a handler serves what was registered when it was
// made. These are wiring bugs and panic: a name registered twice, an unknown
// access, param structure or scope, a name beginning with "rpc.", which is
// reserved, an unknown or repeated protocol, and a notification_ name (or, on
// version 2, a notify_ name) with another scope than its own. One name may be
// registered more than once when no two of the specs share a protocol.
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
	needsNotify := false
	for i, p := range spec.Protocols {
		if !slices.Contains(Protocols(), p) || slices.Contains(spec.Protocols[:i], p) {
			panic(fmt.Sprintf("jsonrpc: method %q has an unknown or repeated protocol %q", spec.Name, p))
		}
	}
	for _, p := range spec.protocols() {
		needsNotify = needsNotify || isNotification(p, spec.Name)
	}
	if needsNotify && spec.Scope != "" && spec.Scope != middleware.ScopeNotifyWrite {
		panic(fmt.Sprintf("jsonrpc: method %q needs scope %s and cannot take %q", spec.Name, middleware.ScopeNotifyWrite, spec.Scope))
	}
	if err := checkDescription(spec); err != nil {
		panic(fmt.Sprintf("jsonrpc: method %q: %v", spec.Name, err))
	}
	extensionsMu.Lock()
	defer extensionsMu.Unlock()
	for _, other := range extensions[spec.Name] {
		for _, p := range spec.protocols() {
			if slices.Contains(other.protocols(), p) {
				panic(fmt.Sprintf("jsonrpc: method %q registered twice", spec.Name))
			}
		}
	}
	spec.Protocols = slices.Clone(spec.Protocols)
	extensions[spec.Name] = append(extensions[spec.Name], spec)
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
		idxSpecs(),
		idxDataSpecs(),
		idxExecutionSpecs(),
		balanceSpecs(),
		idxTransferSpecs(),
		idxSetCodeSpecs(),
		idxABISpecs(),
		executionSpecs(),
		executionCallSpecs(),
		historicalSpecs(),
		addressSpecs(),
		logSpecs(),
		logSpecsV2(),
		filterSpecs(),
		filterSpecsV2(),
		abiSpecs(),
		setCodeSpecs(),
		notificationSpecs(),
		notifyV2Specs(),
		ethSpecs(),
	)
}

// The prefixes of the notification methods' names. A name with one needs
// notify_write whether or not the method is served.
const notifyPrefix = "notify_" // version 2; version 1 has notificationPrefix

// isNotification reports whether name is a notification method of protocol p.
// The version 1 prefix keeps its rule on every version.
func isNotification(p Protocol, name string) bool {
	return strings.HasPrefix(name, notificationPrefix) || p == ProtocolV2 && strings.HasPrefix(name, notifyPrefix)
}

// newRegistry returns, for every protocol, the methods a handler serves by
// name. A name taken twice in a protocol, by the tables or by an extension,
// panics.
func newRegistry() map[Protocol]map[string]*Spec {
	registry := map[Protocol]map[string]*Spec{}
	for _, p := range Protocols() {
		registry[p] = map[string]*Spec{}
	}
	add := func(spec Spec, extension bool) {
		for _, p := range spec.protocols() {
			if _, dup := registry[p][spec.Name]; dup {
				panic(fmt.Sprintf("jsonrpc: method %q is built in and registered again", spec.Name))
			}
			served := spec
			if extension && isNotification(p, spec.Name) {
				served.Scope, served.ScopeSubject, served.NoSnapshot = middleware.ScopeNotifyWrite, notificationSubject, true
			}
			registry[p][spec.Name] = &served
		}
	}
	for _, spec := range builtinSpecs() {
		add(spec, false)
	}

	extensionsMu.RLock()
	defer extensionsMu.RUnlock()
	for _, name := range slices.Sorted(maps.Keys(extensions)) {
		for _, spec := range extensions[name] {
			add(spec, true)
		}
	}
	return registry
}
