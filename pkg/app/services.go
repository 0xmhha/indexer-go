package app

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/rpcproxy"
	"github.com/0xmhha/indexer-go/internal/token"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/features/records"
)

// startServices starts the services of the enabled features (dex.orderbook's
// order books) when this process serves queries. The services started before
// one that fails are closed by the release steps.
func (a *App) startServices(ctx context.Context) error {
	if a.config.NodeRole() == config.RoleIngest {
		return nil
	}
	services, err := a.featureServices()
	if err != nil {
		return err
	}
	deps := feature.ServiceDeps{Storage: a.storage, Logger: a.logger, Events: a.eventBus}
	if a.client != nil {
		deps.Contracts = publicCaller{reader: token.NewEthClientAdapter(a.client.EthClient()), logger: a.logger}
	}
	for _, s := range services {
		if err := s.Service.Start(ctx, deps); err != nil {
			return err
		}
		a.services.add(s)
	}
	return nil
}

// featureServices returns the services of the enabled features: those the
// pipeline registered or, in a process without one (node.role api,
// source.feed), those of the features that are only a service. Both take the
// defaults and the overrides; here an override that names no registered
// feature is skipped.
func (a *App) featureServices() ([]feature.NamedService, error) {
	if a.features != nil {
		return a.features.Services(), nil
	}
	on := map[string]bool{}
	for _, name := range a.defaultFeatures(a.profile) {
		on[name] = true
	}
	maps.Copy(on, a.featureOverrides())
	var enabled []string
	for name, isOn := range on {
		if isOn {
			enabled = append(enabled, name)
		}
	}
	return feature.RegisterServices(enabled, feature.Deps{Storage: a.storage, Logger: a.logger, Settings: a.config.FeatureSettings})
}

// service returns the running service of name, nil when there is none. The
// declared tables are not in services: they run nothing, so they are neither
// started, released nor listed as a served feature.
func (a *App) service(name string) feature.Service {
	if name == records.Name && a.tables != nil {
		return a.tables
	}
	return a.services.get(name)
}

// serviceSet holds the running services. API requests read it while a chain
// of multichain mode closes.
type serviceSet struct {
	mu      sync.RWMutex
	running []feature.NamedService // in start order
}

func (s *serviceSet) add(n feature.NamedService) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = append(s.running, n)
}

func (s *serviceSet) get(name string) feature.Service {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range s.running {
		if n.Name == name {
			return n.Service
		}
	}
	return nil
}

func (s *serviceSet) names() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []string
	for _, n := range s.running {
		out = append(out, n.Name)
	}
	return out
}

func (s *serviceSet) opened() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.running) > 0
}

// close stops the services, the last started first, and forgets them.
func (s *serviceSet) close() {
	s.mu.Lock()
	running := s.running
	s.running = nil
	s.mu.Unlock()
	for _, n := range slices.Backward(running) {
		n.Service.Close()
	}
}

// publicCaller reads the node for the services, whose errors are served by
// the API (order book reconciliation).
type publicCaller struct {
	reader feature.ContractReader
	logger *zap.Logger
}

// CallContract returns the node's answer, or its error as a client may see it.
func (c publicCaller) CallContract(ctx context.Context, call ethereum.CallMsg, blockNumber interface{}) ([]byte, error) {
	out, err := c.reader.CallContract(ctx, call, blockNumber)
	public := rpcproxy.PublicError(err)
	if public != err {
		c.logger.Debug("Order book node call failed", zap.Error(rpcproxy.LogError(public)))
	}
	return out, public
}

// CodeAt returns the node's answer, or its error as a client may see it.
func (c publicCaller) CodeAt(ctx context.Context, contract common.Address, blockNumber interface{}) ([]byte, error) {
	out, err := c.reader.CodeAt(ctx, contract, blockNumber)
	return out, rpcproxy.PublicError(err)
}
