package port

import (
	"context"
)

// FeatureState records which blocks an indexing feature has processed
// (feature registry design, section 8).
type FeatureState struct {
	// Active means the feature has processed every indexed block and keeps
	// processing new ones.
	Active bool `json:"active"`
	// Through is the last block the feature's data is complete for when it
	// is not active (disabled, or backfill in progress).
	Through uint64 `json:"through"`
	// Gap, on an active feature, is a range of earlier blocks it has not
	// processed yet: an order-independent feature enabled on an indexed
	// database processes new blocks at once and fills the gap in the
	// background (online backfill).
	Gap *BlockRange `json:"gap,omitempty"`
	// Definition, on a part of a feature (a records table), identifies what
	// the part indexes, so a part whose definition changed is detected.
	Definition string `json:"definition,omitempty"`
}

// Complete reports that the feature's data covers every indexed block: it is
// active with no gap left to fill. The zero value, a feature with no record,
// is not complete.
func (st FeatureState) Complete() bool { return st.Active && st.Gap == nil }

// BlockRange is an inclusive range of block heights.
type BlockRange struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

// FeatureStateStore keeps feature states.
type FeatureStateStore interface {
	FeatureStates(ctx context.Context) (map[string]FeatureState, error)
	SetFeatureState(ctx context.Context, name string, st FeatureState) error
}
