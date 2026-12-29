package rules

import (
	"context"
	"fmt"
	"math/big"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// DeepReorgSettings say what a deep reorganization is.
type DeepReorgSettings struct {
	// MinDepth is the smallest deep number of removed blocks, 1 or more.
	MinDepth uint64
}

// DefaultDeepReorgSettings report reorganizations of 4 blocks or more.
func DefaultDeepReorgSettings() DeepReorgSettings { return DeepReorgSettings{MinDepth: 4} }

// DeepReorg reports reorganizations that removed many blocks.
//
// The rule: BlockInput.ReorgDepth of the block is MinDepth or more. There is
// one finding about the block, the first of the new branch, high. Its score is
// the depth over MinDepth and its evidence the block.
//
// It knows only the depth whoever builds the view gives, so it misses a
// reorganization that happened while nothing was running, and several shallow
// ones in a row. It also reports an indexer that moved from a node on a stale
// branch to another, although the chain did not reorganize.
type DeepReorg struct{ minDepth uint64 }

// NewDeepReorg makes the detector.
func NewDeepReorg(s DeepReorgSettings) (*DeepReorg, error) {
	if s.MinDepth == 0 {
		return nil, fmt.Errorf("%w: depth 0 is no reorganization", ErrSettings)
	}
	return &DeepReorg{minDepth: s.MinDepth}, nil
}

// ID returns "deep-reorg".
func (*DeepReorg) ID() string { return "deep-reorg" }

// Version returns the version of the rule.
func (*DeepReorg) Version() string { return version }

// Category returns anomaly.CategoryNetworkDoS.
func (*DeepReorg) Category() anomaly.Category { return anomaly.CategoryNetworkDoS }

// AnalyzeBlock judges the depth the view names.
func (d *DeepReorg) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	if err := ctx.Err(); err != nil || view.ReorgDepth() < d.minDepth {
		return nil, err
	}
	return blockFinding(view, d, judgement{
		severity: anomaly.SeverityHigh,
		score:    ratio(new(big.Int).SetUint64(view.ReorgDepth()), new(big.Int).SetUint64(d.minDepth)),
		evidence: ofBlock(view),
	})
}
