package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/mcp"
)

// maxFeatureName is the most bytes of a feature name an answer holds.
const maxFeatureName = 128

type featureReader interface {
	FeatureStates(ctx context.Context) (map[string]port.FeatureState, error)
}

// Feature is how far an indexing feature covers the indexed blocks.
type Feature struct {
	// Name is the name the operator's configuration gives the feature.
	Name     ai.Code          `json:"name"`
	Active   bool             `json:"active"`
	Complete bool             `json:"complete"`
	Through  uint64           `json:"through,omitempty"`
	Gap      *port.BlockRange `json:"gap,omitempty"`
}

// Status is what the database holds. Found is false before the first block.
type Status struct {
	Head
	BlockHash       *common.Hash `json:"block_hash,omitempty"`
	BlockTime       uint64       `json:"block_time,omitempty"`
	Features        []Feature    `json:"features"`
	OmittedFeatures int          `json:"omitted_features,omitempty"`
}

func (s *set) status(ctx context.Context) (Status, error) {
	var out Status
	err := s.read(ctx, func(ctx context.Context, v view) error {
		out = Status{Head: v.head}
		var block *model.Block
		if v.indexed {
			var err error
			if block, err = s.blockAt(ctx, v.head.Height); err != nil {
				return err
			}
		}
		if block != nil {
			hash := block.Hash
			out.Found, out.BlockHash, out.BlockTime = true, &hash, block.Time
		}
		features, err := s.features(ctx)
		if err != nil {
			return err
		}
		whole := out
		out, err = fit(s, min(len(features), maxListed), func(k int) Status {
			cut := whole
			cut.Features, cut.OmittedFeatures = features[:k], len(features)-k
			return cut
		})
		return err
	})
	return out, err
}

// features lists the feature states by name, empty when the store keeps none.
func (s *set) features(ctx context.Context) ([]Feature, error) {
	reader, ok := s.store.(featureReader)
	if !ok {
		return []Feature{}, nil
	}
	var states map[string]port.FeatureState
	if err := s.query(ctx, func(ctx context.Context) (err error) {
		states, err = reader.FeatureStates(ctx)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the feature states: %w", err)
	}
	out := make([]Feature, 0, len(states))
	for _, name := range slices.Sorted(maps.Keys(states)) {
		st := states[name]
		short := strings.ToValidUTF8(name[:min(len(name), maxFeatureName)], "")
		out = append(out, Feature{Name: ai.Code(short), Active: st.Active, Complete: st.Complete(),
			Through: st.Through, Gap: st.Gap})
	}
	return out, nil
}

func (s *set) statusTool() mcp.Tool {
	return tool{
		spec: mcp.ToolSpec{Name: "indexer_get_status", Title: "Indexer status",
			Description: "The latest indexed block and which indexing features cover every indexed block.",
			Input:       object(nil)},
		run: func(ctx context.Context, _ json.RawMessage) (any, error) { return s.status(ctx) },
	}
}
