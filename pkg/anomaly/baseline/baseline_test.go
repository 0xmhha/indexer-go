package baseline_test

import (
	"math"
	"math/big"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/anomaly/baseline"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var (
	scale    = big.NewInt(baseline.Scale)
	maxValue = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), baseline.MaxBits), big.NewInt(1))
)

func n(v int64) *big.Int { return big.NewInt(v) }

func of(t testing.TB, weight anomaly.Score, samples ...*big.Int) baseline.Baseline {
	t.Helper()
	var b baseline.Baseline
	for _, x := range samples {
		var err error
		b, err = b.Add(x, weight)
		require.NoError(t, err)
	}
	return b
}

func repeated(v int64, times int) []*big.Int {
	out := make([]*big.Int, times)
	for i := range out {
		out[i] = n(v)
	}
	return out
}

// With a weight of one half the values are exact and small enough to check by
// hand: 10, 20 gives mean 15 and variance 25.
func TestByHand(t *testing.T) {
	b := of(t, 500_000, n(10), n(20))
	assert.Equal(t, uint64(2), b.Count())
	assert.Equal(t, new(big.Int).Mul(n(15), scale), b.Mean())
	assert.Equal(t, new(big.Int).Mul(n(25), new(big.Int).Mul(scale, scale)), b.Variance())
	assert.Equal(t, new(big.Int).Mul(n(5), scale), b.Deviation(0))

	for _, tt := range []struct {
		x    int64
		want anomaly.Score
	}{{15, 0}, {30, 3_000_000}, {0, -3_000_000}, {16, 200_000}} {
		z, ok := b.ZScore(n(tt.x), 0)
		require.True(t, ok)
		assert.Equal(t, tt.want, z, "x=%d", tt.x)
	}
	assert.Equal(t, n(30), b.Limit(3_000_000, 0))
	assert.Equal(t, n(31), b.Limit(3_000_001, 0), "rounded up")
	assert.Equal(t, n(5), b.Limit(-2_000_000, 0))
	assert.Zero(t, b.Limit(-3_000_000, 0).Sign())
	assert.Zero(t, b.Limit(-4_000_000, 0).Sign(), "no sample is below 0")
}

func TestEmptyAndZeroVariance(t *testing.T) {
	var empty baseline.Baseline
	assert.Zero(t, empty.Count())
	_, ok := empty.ZScore(n(100), 100_000)
	assert.False(t, ok, "no sample")

	first := of(t, 100_000, n(7))
	assert.Equal(t, new(big.Int).Mul(n(7), scale), first.Mean())
	assert.Zero(t, first.Variance().Sign())

	constant := of(t, 100_000, repeated(100, 50)...)
	_, ok = constant.ZScore(n(1000), 0)
	assert.False(t, ok, "no deviation and no floor")
	assert.Nil(t, constant.Limit(6_000_000, 0))

	z, ok := constant.ZScore(n(1000), 100_000) // the floor is a tenth of the mean
	require.True(t, ok)
	assert.Equal(t, anomaly.Score(90_000_000), z)
	assert.Equal(t, n(160), constant.Limit(6_000_000, 100_000))

	zero := of(t, 100_000, repeated(0, 3)...)
	_, ok = zero.ZScore(n(1), 100_000)
	assert.False(t, ok, "a mean of zero gives no floor")
}

func TestAddRefusals(t *testing.T) {
	var b baseline.Baseline
	for _, w := range []anomaly.Score{0, -1, anomaly.ScoreScale + 1} {
		_, err := b.Add(n(1), w)
		assert.ErrorIs(t, err, baseline.ErrWeight, "weight %d", w)
	}
	for _, x := range []*big.Int{nil, n(-1), new(big.Int).Add(maxValue, n(1))} {
		_, err := b.Add(x, 100_000)
		assert.ErrorIs(t, err, baseline.ErrSample, "sample %s", x)
	}
}

// A Baseline is a value: neither Add nor changing what it returned or was
// given changes it.
func TestValue(t *testing.T) {
	x := n(10)
	b := of(t, 500_000, x, n(20))
	x.SetInt64(99)
	b.Mean().SetInt64(1)
	b.Variance().SetInt64(1)
	_, err := b.Add(n(1000), 500_000)
	require.NoError(t, err)
	assert.Equal(t, of(t, 500_000, n(10), n(20)), b)
}

func TestExtremes(t *testing.T) {
	var samples []*big.Int
	for i := range 200 {
		samples = append(samples, []*big.Int{maxValue, n(0)}[i%2])
	}
	b := of(t, 500_000, samples...)
	bound := new(big.Int).Mul(maxValue, scale)
	assert.LessOrEqual(t, b.Mean().Cmp(bound), 0)
	assert.LessOrEqual(t, b.Variance().Cmp(new(big.Int).Mul(bound, bound)), 0)

	tiny := of(t, 500_000, n(1), n(1))
	z, ok := tiny.ZScore(maxValue, 1)
	require.True(t, ok)
	assert.Equal(t, anomaly.Score(math.MaxInt64), z, "saturates")
	assert.Equal(t, maxValue, of(t, 500_000, maxValue, n(0)).Limit(math.MaxInt64, 0), "capped")
}

// exact is the same baseline in rational numbers.
type exact struct{ mean, variance *big.Rat }

func (e *exact) add(x *big.Int, weight anomaly.Score) {
	v := new(big.Rat).SetInt(x)
	if e.mean == nil {
		e.mean, e.variance = v, new(big.Rat)
		return
	}
	a := big.NewRat(int64(weight), anomaly.ScoreScale)
	diff := new(big.Rat).Sub(v, e.mean)
	incr := new(big.Rat).Mul(a, diff)
	e.mean = new(big.Rat).Add(e.mean, incr)
	e.variance = new(big.Rat).Add(e.variance, new(big.Rat).Mul(diff, incr))
	e.variance.Mul(e.variance, new(big.Rat).Sub(big.NewRat(1, 1), a))
}

// The fixed-point values stay within the stated bounds of the exact ones:
// 1/(weight*Scale) for the mean and (3*range+1)/(weight*Scale) for the
// variance. The z-score differs from the exact one by less than two millionths
// plus what those bounds allow, checked by squaring.
func TestAgainstExactArithmetic(t *testing.T) {
	for _, weight := range []anomaly.Score{10_000, 100_000, 333_333, 900_000} {
		for _, top := range []int64{2, 1000, 1_000_000_000_000} {
			rng := rand.New(rand.NewPCG(uint64(weight), uint64(top)))
			var b baseline.Baseline
			var e exact
			// 1/(weight*Scale)
			unit := new(big.Rat).SetFrac(n(anomaly.ScoreScale), new(big.Int).Mul(n(int64(weight)), scale))
			varBound := new(big.Rat).Mul(unit, big.NewRat(3*top+1, 1))
			for i := range 150 {
				x := n(rng.Int64N(top))
				if i > 20 && !exactZ(t, b, e, x) {
					t.Fatalf("z-score: weight %d, top %d, sample %d", weight, top, i)
				}
				var err error
				b, err = b.Add(x, weight)
				require.NoError(t, err)
				e.add(x, weight)

				mean := new(big.Rat).SetFrac(b.Mean(), scale)
				require.LessOrEqual(t, mean.Sub(mean, e.mean).Abs(mean).Cmp(unit), 0, "mean, sample %d", i)
				variance := new(big.Rat).SetFrac(b.Variance(), new(big.Int).Mul(scale, scale))
				require.LessOrEqual(t, variance.Sub(variance, e.variance).Abs(variance).Cmp(varBound), 0, "variance, sample %d", i)
			}
		}
	}
}

// exactZ reports whether b's z-score of x is within tolerance of the exact one.
func exactZ(t *testing.T, b baseline.Baseline, e exact, x *big.Int) bool {
	t.Helper()
	z, ok := b.ZScore(x, 0)
	if e.variance.Cmp(big.NewRat(1, 1)) < 0 {
		return true // the bound on the variance says little here
	}
	require.True(t, ok)
	diff := new(big.Rat).Sub(new(big.Rat).SetInt(x), e.mean)
	square := new(big.Rat).Quo(new(big.Rat).Mul(diff, diff), e.variance)
	got := new(big.Rat).Abs(big.NewRat(int64(z), anomaly.ScoreScale))
	// 2 millionths for truncation and root, and 1e-5 of the value
	slack := new(big.Rat).Add(big.NewRat(2, anomaly.ScoreScale), new(big.Rat).Mul(got, big.NewRat(1, 100_000)))
	low := new(big.Rat).Sub(got, slack)
	if low.Sign() < 0 {
		low.SetInt64(0)
	}
	high := new(big.Rat).Add(got, slack)
	return new(big.Rat).Mul(low, low).Cmp(square) <= 0 && square.Cmp(new(big.Rat).Mul(high, high)) <= 0
}

// The same samples give the same state, also when run side by side.
func TestSameSamplesSameState(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	var samples []*big.Int
	for range 5000 {
		samples = append(samples, n(rng.Int64()))
	}
	want := of(t, 100_000, samples...)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { assert.Equal(t, want, of(t, 100_000, samples...)) })
	}
	wg.Wait()
}

// One Baseline may be read by several goroutines.
func TestShared(t *testing.T) {
	b := of(t, 100_000, n(10), n(30), n(20))
	want, err := b.Add(n(50), 100_000)
	require.NoError(t, err)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				got, err := b.Add(n(50), 100_000)
				assert.NoError(t, err)
				assert.Equal(t, want, got)
				b.ZScore(n(50), 100_000)
				b.Limit(6_000_000, 100_000)
			}
		})
	}
	wg.Wait()
}
