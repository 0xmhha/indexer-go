package graphql

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// chunks is how many GetBlocks calls a scan of [from, to] makes.
func chunks(from, to uint64) uint64 { return (to-from)/blockReadChunk + 1 }

// The planned reads visit every height that may match, in order, and make no
// more GetBlocks calls than one read of the whole range.
func TestHeightScans(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // reproducible test data
	for range 3000 {
		from := uint64(r.IntN(100))
		to := from + uint64(r.IntN(600))
		through := from + uint64(r.IntN(int(to-from)+1))
		var heights []uint64
		density := r.IntN(100) + 1
		for h := from; h <= through; h++ {
			if r.IntN(density) == 0 {
				heights = append(heights, h)
			}
		}
		visited := map[uint64]bool{}
		var calls, next uint64
		for _, s := range heightScans(heights, through, to) {
			require.GreaterOrEqual(t, s.from, max(next, from))
			require.GreaterOrEqual(t, s.to, s.from)
			require.LessOrEqual(t, s.to, to)
			calls += chunks(s.from, s.to)
			for h := s.from; h <= s.to; h++ {
				visited[h] = true
			}
			next = s.to + 1
		}
		require.LessOrEqual(t, calls, chunks(from, to), "heights %v through %d of [%d, %d]", heights, through, from, to)
		for _, h := range heights {
			require.True(t, visited[h], "height %d", h)
		}
		for h := through + 1; h <= to; h++ {
			require.True(t, visited[h], "unknown height %d", h)
		}
	}
}

func TestHeightScansAtTheLargestHeight(t *testing.T) {
	top := uint64(math.MaxUint64)
	assert.Equal(t, []blockScan{{from: top, to: top, first: blockReadChunk}}, heightScans([]uint64{top}, top, top))
	assert.Empty(t, heightScans(nil, top, top))
}

func TestTransactionScanSkips(t *testing.T) {
	s := transactionScan{heights: []uint64{3, 7}, through: 9, known: true}
	for h, want := range map[uint64]bool{3: false, 4: true, 7: false, 9: true, 10: false} {
		assert.Equal(t, want, s.skips(h), "height %d", h)
	}
	assert.False(t, transactionScan{}.skips(0))
}
