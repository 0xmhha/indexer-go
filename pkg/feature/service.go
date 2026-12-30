package feature

import (
	"context"
	"fmt"
	"slices"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// Service is a long-running part of a feature that the process serving
// queries owns: it handles no block and keeps no data of its own.
type Service interface {
	// Start starts the service. When it fails it leaves nothing running.
	Start(ctx context.Context, d ServiceDeps) error
	// Close stops a started service and waits for its goroutines.
	Close()
}

// ServiceDeps are what a service is started with.
type ServiceDeps struct {
	// Storage is the indexer's storage (see Deps.Storage).
	Storage port.Reader
	Logger  *zap.Logger
	// Events is the process's event bus, nil when there is none.
	Events *events.EventBus
	// Contracts reads contracts on the node, nil without one. Its errors are
	// as a client may see them.
	Contracts ContractReader
}

// ServiceRegistrar is implemented by a registrar that takes services (a
// Registrar may not implement it). A service is named by its feature.
//
// A process without a pipeline (node.role api, source.feed) registers only
// ServiceOnly features, so the service of a feature that also handles blocks
// does not start there. In such a process Register gets only the Storage,
// Logger and Settings of Deps.
type ServiceRegistrar interface {
	// OnService adds the feature's service. A feature has at most one: a
	// second is an error of the registration.
	OnService(s Service)
}

// ServiceOnly is implemented by features that register a service and nothing
// else, so that a process that handles no block registers them too.
type ServiceOnly interface {
	ServiceOnly() bool
}

// NamedService is a registered service.
type NamedService struct {
	// Name is the name of the feature that registered it.
	Name    string
	Service Service
}

// Services returns the services the features registered, in feature order.
func (p *Pipeline) Services() []NamedService { return slices.Clone(p.services) }

// RegisterServices returns the services of the ServiceOnly features among
// enabled, for a process that builds no pipeline (node.role api). It
// registers no other feature and does not check requirements, which concern
// the process that indexes. A feature's error is returned as it is.
func RegisterServices(enabled []string, deps Deps) ([]NamedService, error) {
	p := &Pipeline{deps: deps, enabled: map[string]bool{}}
	names := slices.Sorted(slices.Values(enabled))
	for _, n := range names {
		p.enabled[n] = true
	}
	for _, n := range names {
		mu.RLock()
		f := features[n]
		mu.RUnlock()
		if s, ok := f.(ServiceOnly); !ok || !s.ServiceOnly() {
			continue
		}
		if err := f.Register(&registrar{p: p, feature: n}); err != nil {
			return nil, err
		}
		if p.misuse != nil {
			return nil, p.misuse
		}
	}
	return p.services, nil
}

func (r *registrar) OnService(s Service) {
	// Features register one after another, so the last service is this one's.
	if n := len(r.p.services); n > 0 && r.p.services[n-1].Name == r.feature {
		r.p.misuse = fmt.Errorf("feature %q registers a second service", r.feature)
		return
	}
	r.p.services = append(r.p.services, NamedService{Name: r.feature, Service: s})
}
