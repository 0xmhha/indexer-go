package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/0xmhha/indexer-go/internal/features/dex/orderbook"
	"github.com/0xmhha/indexer-go/pkg/api"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
)

// noCommit is what the command line holds as the commit of a build that was
// given none.
const noCommit = "none"

// apiBuildInfo is what /version says about the build b.
func apiBuildInfo(b BuildInfo) api.BuildInfo {
	out := api.BuildInfo{Version: b.Version, Commit: b.Commit}
	if out.Commit == noCommit {
		out.Commit = ""
	}
	return out
}

// chainDescription is what /version says about the chain this App serves. A
// process that indexes names every feature it enables. An API process runs no
// block handler, so it names the features the indexing process recorded in
// the database, and those without a record that it serves itself
// (dex.orderbook).
func (a *App) chainDescription() api.ChainDescription {
	var d api.ChainDescription
	if a.profile != nil {
		d.Profile = a.profile.ID()
	}
	if a.chainID != nil && a.chainID.IsUint64() {
		id := a.chainID.Uint64()
		d.ChainID = &id
	}
	if a.features != nil {
		names := a.features.Enabled()
		d.Features = func(context.Context) []string { return names }
	} else if states, ok := a.storage.(port.FeatureStateStore); ok {
		var own []string
		if a.orderBook != nil {
			own = append(own, orderbook.Name)
		}
		cache := &featureCache{
			read: func(ctx context.Context) ([]string, error) {
				return storedFeatures(ctx, states, own...)
			},
			now:     time.Now,
			timeout: featureReadTimeout,
			logger:  a.logger,
		}
		d.Features = cache.Features
	}
	return d
}

// storedFeatures returns the features recorded active in store and own,
// sorted: nil when store records no feature at all, which tells nothing
// about them.
func storedFeatures(ctx context.Context, store port.FeatureStateStore, own ...string) ([]string, error) {
	states, err := store.FeatureStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the feature states: %w", err)
	}
	if len(states) == 0 {
		return nil, nil
	}
	names := append([]string{}, own...)
	for unit, st := range states {
		if st.Active {
			names = append(names, feature.FeatureOf(unit))
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
