package config

import (
	"maps"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/0xmhha/indexer-go/pkg/feed"
)

// Clone returns a copy of the configuration that shares no map, slice or
// pointer with it. Two things stay the same ones: WindowStorage.Now, a
// function, and EventBus.Redis and EventBus.Kafka, which point to a type
// without fields. A new map, slice or pointer field is copied here;
// TestChainAppConfigSharesNothing (pkg/app) fails until it is.
func (c *Config) Clone() *Config {
	out := *c

	out.WindowStorage.Volumes = maps.Clone(c.WindowStorage.Volumes)
	out.WindowStorage.Windows = maps.Clone(c.WindowStorage.Windows)
	out.RPC.FallbackEndpoints = slices.Clone(c.RPC.FallbackEndpoints)
	out.Source.Execution = cloneExecution(c.Source.Execution)
	out.Source.Feed = cloneFeed(c.Source.Feed)
	out.Indexer.AtomicBlock = clonePointer(c.Indexer.AtomicBlock)
	out.Indexer.ProfileSource = clonePointer(c.Indexer.ProfileSource)
	out.API.AllowedOrigins = slices.Clone(c.API.AllowedOrigins)
	out.API.TrustedProxies = slices.Clone(c.API.TrustedProxies)
	out.API.Keys = maps.Clone(c.API.Keys)
	out.API.KeyScopes = maps.Clone(c.API.KeyScopes)
	for label, scopes := range out.API.KeyScopes {
		out.API.KeyScopes[label] = slices.Clone(scopes)
	}
	out.MultiChain.Chains = slices.Clone(c.MultiChain.Chains)
	for i := range out.MultiChain.Chains {
		cloneChain(&out.MultiChain.Chains[i])
	}
	out.Notifications.OperatorLabels = slices.Clone(c.Notifications.OperatorLabels)
	out.Notifications.Webhook.AllowedHosts = slices.Clone(c.Notifications.Webhook.AllowedHosts)
	out.Verifier.AllowedVersions = slices.Clone(c.Verifier.AllowedVersions)
	out.AccountAbstraction.EntryPointAddresses = slices.Clone(c.AccountAbstraction.EntryPointAddresses)
	out.Operations.Capacity = clonePointer(c.Operations.Capacity)
	out.Operations.Observation = clonePointer(c.Operations.Observation)
	out.Features = cloneFeatures(c.Features)
	out.legacyEventBusEnv = slices.Clone(c.legacyEventBusEnv)
	return &out
}

// clonePointer returns a pointer to a copy of *p, nil for nil. It copies one
// level: the caller clones what the value refers to.
func clonePointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// cloneChain replaces what a chain entry refers to with copies.
func cloneChain(c *ChainConfig) {
	c.Feed = cloneFeed(c.Feed)
	c.CoalesceReads = clonePointer(c.CoalesceReads)
	c.FallbackEndpoints = slices.Clone(c.FallbackEndpoints)
	c.StatePrefetch = clonePointer(c.StatePrefetch)
	c.StateBatchSize = clonePointer(c.StateBatchSize)
	c.AcquisitionQueue = clonePointer(c.AcquisitionQueue)
	c.QueueBlocks = clonePointer(c.QueueBlocks)
	c.QueueMaxBytes = clonePointer(c.QueueMaxBytes)
	c.Features = cloneFeatures(c.Features)
}

func cloneExecution(e *ExecutionSourceConfig) *ExecutionSourceConfig {
	out := clonePointer(e)
	if out == nil {
		return nil
	}
	out.Ingress = clonePointer(out.Ingress)
	if out.Ingress != nil {
		out.Ingress.Peer.Peers = slices.Clone(out.Ingress.Peer.Peers)
	}
	out.Consensus = clonePointer(out.Consensus)
	out.RequiredStateProofs = clonePointer(out.RequiredStateProofs)
	if p := out.RequiredStateProofs; p != nil {
		p.Targets = slices.Clone(p.Targets)
		for i := range p.Targets {
			p.Targets[i].Slots = slices.Clone(p.Targets[i].Slots)
		}
	}
	return out
}

func cloneFeed(f *feed.Config) *feed.Config {
	out := clonePointer(f)
	if out == nil {
		return nil
	}
	out.CallTraces = clonePointer(out.CallTraces)
	out.Telemetry = clonePointer(out.Telemetry)
	out.StateProofs = clonePointer(out.StateProofs)
	if p := out.StateProofs; p != nil {
		p.Accounts = slices.Clone(p.Accounts)
		for i := range p.Accounts {
			p.Accounts[i].Slots = slices.Clone(p.Accounts[i].Slots)
		}
	}
	out.Projections = slices.Clone(out.Projections)
	out.Peers = slices.Clone(out.Peers)
	return out
}

func cloneFeatures(features map[string]FeatureConfig) map[string]FeatureConfig {
	out := maps.Clone(features)
	for name, fc := range out {
		fc.Enabled = clonePointer(fc.Enabled)
		fc.settings = *cloneNode(&fc.settings, map[*yaml.Node]*yaml.Node{})
		out[name] = fc
	}
	return out
}

// cloneNode copies a YAML node with its content and alias targets. seen holds
// the copies made so far, so a node reached twice is one node in the copy.
func cloneNode(n *yaml.Node, seen map[*yaml.Node]*yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	if out, ok := seen[n]; ok {
		return out
	}
	out := clonePointer(n)
	seen[n] = out
	out.Alias = cloneNode(n.Alias, seen)
	out.Content = slices.Clone(n.Content)
	for i, child := range out.Content {
		out.Content[i] = cloneNode(child, seen)
	}
	return out
}
