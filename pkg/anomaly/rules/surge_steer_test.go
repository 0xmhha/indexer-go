package rules_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/anomaly/baseline"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules"
)

// defaultSurge has the default settings and watches the tokens of the tests.
func defaultSurge(t testing.TB) *rules.TransferSurge {
	t.Helper()
	return surge(t, func(s *rules.TransferSurgeSettings) {
		s.MinSamples = rules.DefaultTransferSurgeSettings().MinSamples
	})
}

// after reads 40 ordinary blocks of about 1,000 and then the amounts.
func after(t testing.TB, amounts ...int64) []uint64 {
	t.Helper()
	return run(t, defaultSurge(t), chain(t, none, 0, append(steady(40), amounts...)...))
}

// Amounts just below the limit, block after block, raise the limit, but slowly.
func TestTransferSurgeSteeredUp(t *testing.T) {
	d := defaultSurge(t)
	blocks := chain(t, none, 0, steady(40)...)
	require.Empty(t, run(t, d, blocks))
	last := blocks[len(blocks)-1]
	bounds := map[int]int64{1: 1_700, 10: 6_000, 25: 40_000}
	for i := 1; i <= 25; i++ {
		amount := d.LargestSilent(tokenA).Int64()
		if bound, ok := bounds[i]; ok {
			assert.Less(t, amount, bound, "silent amount of block %d", i)
		}
		last = next(t, last, 0, moving(tokenA, amount)...)
		require.Empty(t, run(t, d, []anomaly.BlockAnalysisView{last}), "block %d", i)
	}
}

// A block that moves almost nothing does not hide the drain after it.
func TestTransferSurgeSteeredByDust(t *testing.T) {
	for _, drain := range []int64{2_000, 2_500} {
		assert.Equal(t, []uint64{41}, after(t, drain), "without dust")
		assert.Equal(t, []uint64{42}, after(t, 1, drain), "after one dust block")
		assert.Equal(t, []uint64{44}, after(t, 1, 1, 1, drain), "after three")
	}
	// Enough dust blocks still hide it: 9 do not, 10 do.
	assert.Equal(t, []uint64{50}, after(t, append(repeat(1, 9), 2_000)...))
	assert.Empty(t, after(t, append(repeat(1, 10), 2_000)...))
}

// A reported surge does not hide one of twice the usual amount after it.
func TestTransferSurgeAfterSurge(t *testing.T) {
	assert.Equal(t, []uint64{41, 42}, after(t, 100_000, 2_000))
}

// With k*k <= 1/(1-w) the variance could only shrink, whatever the blocks move.
func TestTransferSurgeLearnZScore(t *testing.T) {
	for _, tt := range []struct {
		weight, k anomaly.Score
		ok        bool
	}{
		{100_000, 0, false}, {100_000, -1, false}, {100_000, 1_000_000, false},
		{100_000, 1_054_092, false}, {100_000, 1_054_093, true},
		{750_000, 2_000_000, false}, {750_000, 2_000_001, true},
		{100_000, 1 << 62, true},
	} {
		s := surgeSettings()
		s.Weight, s.LearnZScore = tt.weight, tt.k
		_, err := rules.NewTransferSurge(s)
		if tt.ok {
			assert.NoError(t, err, "weight %s, k %s", tt.weight, tt.k)
		} else {
			assert.ErrorIs(t, err, rules.ErrSettings, "weight %s, k %s", tt.weight, tt.k)
		}
	}
}

// A baseline that cannot be updated is the block's error, not silence.
func TestTransferSurgeUpdateError(t *testing.T) {
	d := surge(t, nil)
	d.BreakWeight()
	_, err := d.AnalyzeBlock(context.Background(), chain(t, none, 0, 1000)[0])
	require.ErrorIs(t, err, baseline.ErrWeight)
	assert.Empty(t, d.State())
}
