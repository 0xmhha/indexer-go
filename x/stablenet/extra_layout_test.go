package stablenet

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Positions the epoch fixtures in this package build extra data with. The
// production code gets them from the WBFT capability layout.
const (
	extraFields    = 10
	extraEpochInfo = 9
)

func TestExtraConstantsMatchLayout(t *testing.T) {
	require.Equal(t, extraFields, extraLayout.Elements())
	require.True(t, extraLayout.HasGasTip(), "StableNet carries the Anzeon gas tip")
	require.Equal(t, extraFields-1, extraEpochInfo, "epoch info is the last element")
}
