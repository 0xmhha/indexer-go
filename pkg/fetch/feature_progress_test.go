package fetch

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func TestRolledBackState(t *testing.T) {
	gap := func(from, to uint64) *port.BlockRange { return &port.BlockRange{From: from, To: to} }
	for _, tc := range []struct {
		name    string
		in      port.FeatureState
		block   uint64
		want    port.FeatureState
		changed bool
	}{
		{"off above", port.FeatureState{Through: 9}, 5, port.FeatureState{Through: 4}, true},
		{"off at the block", port.FeatureState{Through: 5}, 5, port.FeatureState{Through: 4}, true},
		{"off below", port.FeatureState{Through: 4}, 5, port.FeatureState{Through: 4}, false},
		{"off, fork at genesis", port.FeatureState{Through: 9}, 1, port.FeatureState{}, true},
		{"off, only genesis", port.FeatureState{}, 1, port.FeatureState{}, false},
		{"definition kept", port.FeatureState{Through: 9, Definition: "d"}, 5, port.FeatureState{Through: 4, Definition: "d"}, true},
		{"complete", port.FeatureState{Active: true}, 5, port.FeatureState{Active: true}, false},
		{"gap below", port.FeatureState{Active: true, Gap: gap(1, 4)}, 5, port.FeatureState{Active: true, Gap: gap(1, 4)}, false},
		{"gap shortened", port.FeatureState{Active: true, Gap: gap(2, 9)}, 5, port.FeatureState{Active: true, Gap: gap(2, 4)}, true},
		{"gap of one block left", port.FeatureState{Active: true, Gap: gap(4, 5)}, 5, port.FeatureState{Active: true, Gap: gap(4, 4)}, true},
		{"gap removed", port.FeatureState{Active: true, Gap: gap(5, 9)}, 5, port.FeatureState{Active: true}, true},
		{"gap from genesis, fork at genesis", port.FeatureState{Active: true, Gap: gap(0, 9)}, 1, port.FeatureState{Active: true, Gap: gap(0, 0)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := rolledBackState(tc.in, tc.block)
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.changed, changed)
		})
	}
}
