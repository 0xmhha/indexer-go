package app

import (
	"context"

	"github.com/0xmhha/indexer-go/internal/projection"
	"github.com/0xmhha/indexer-go/pkg/capture"
	"github.com/0xmhha/indexer-go/pkg/chainfeed/evmlookup"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	registry "github.com/0xmhha/indexer-go/pkg/projection"
	"github.com/0xmhha/indexer-go/pkg/source"
)

// projectionDeps is what the workers of a feed's projections read and write.
type projectionDeps struct {
	store   *capture.Store
	profile chains.BinaryProfile
	fresh   source.CanonicalReader
}

// newProjectionRegistry returns the registry of the projections a feed's
// settings can name.
func newProjectionRegistry() (*registry.Registry[projectionDeps], error) {
	r := registry.New[projectionDeps]()
	for _, d := range projectionDescriptors() {
		if err := r.Register(d); err != nil {
			return nil, err
		}
	}
	return r, nil
}

func projectionDescriptors() []registry.Descriptor[projectionDeps] {
	// The lookup and search definitions depend on the chain profile.
	lookup := func(search bool) func(projectionDeps) string {
		return func(d projectionDeps) string {
			_, definition := evmlookup.Cursor(d.profile.ID(), search)
			return definition
		}
	}
	return []registry.Descriptor[projectionDeps]{
		{
			Name:       projection.Summary,
			Definition: func(projectionDeps) string { return projection.SummaryDefinition },
			Run: func(ctx context.Context, d projectionDeps) error {
				return projection.RunSummary(ctx, d.store, d.profile, d.fresh)
			},
		},
		{
			Name:       model.SourceLookupWorker,
			Definition: lookup(false),
			Run: func(ctx context.Context, d projectionDeps) error {
				return evmlookup.Run(ctx, d.store, d.profile)
			},
		},
		{
			Name:       model.SourceSearchWorker,
			Definition: lookup(true),
			Run: func(ctx context.Context, d projectionDeps) error {
				return evmlookup.RunSearch(ctx, d.store, d.profile)
			},
		},
	}
}
