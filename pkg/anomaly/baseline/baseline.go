// Package baseline keeps the usual size of a series of amounts and says how
// far a new amount is from it, in fixed point.
//
// A Baseline is the exponentially weighted mean and variance of the samples
// added to it. With weight a in (0,1], the first sample is the mean and the
// variance is 0, and each further sample x gives
//
//	d        = x - mean
//	mean'    = mean + a*d
//	variance' = (1-a) * (variance + d*(a*d))
//
// The z-score of x is (x - mean) / deviation, where the deviation is the square
// root of the variance, or a given share of the mean when that is larger.
//
// The mean is kept in units of 1/Scale of a sample and the variance in units of
// 1/Scale^2, both as math/big integers. Divisions truncate toward zero and the
// square root rounds down. Samples are from 0 to 2^MaxBits-1, so nothing
// overflows and a Baseline stays small: its values are below 2^300 and 2^600.
// Against exact arithmetic, the mean is off by less than 1/(a*Scale) and the
// variance by less than (3*r+1)/(a*Scale), where r is the difference of the
// largest and the smallest sample.
//
// The values depend only on the samples and their order.
package baseline

import (
	"errors"
	"fmt"
	"math"
	"math/big"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

const (
	// Scale is the number of units of the mean that make one of a sample.
	Scale = 1_000_000_000_000
	// MaxBits is the size of the largest sample.
	MaxBits = 256
)

// Reasons Add refuses a sample or a weight.
var (
	ErrSample = errors.New("sample out of range")
	ErrWeight = errors.New("weight out of range")
)

var (
	scale     = big.NewInt(Scale)
	one       = big.NewInt(anomaly.ScoreScale)
	maxSample = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), MaxBits), big.NewInt(1))
)

// Baseline is a value: Add returns a new one and leaves the old one as it was,
// so keeping a copy is enough to take samples back. The zero Baseline has no
// sample. It is safe for concurrent use.
type Baseline struct {
	mean, variance *big.Int // never changed once set; nil without a sample
	count          uint64
}

// Add returns the baseline with the sample x, from 0 to 2^MaxBits-1. weight is
// that of x, above 0 and at most 1.
func (b Baseline) Add(x *big.Int, weight anomaly.Score) (Baseline, error) {
	if weight <= 0 || weight > anomaly.ScoreScale {
		return b, fmt.Errorf("%w: %s", ErrWeight, weight)
	}
	if x == nil || x.Sign() < 0 || x.Cmp(maxSample) > 0 {
		return b, fmt.Errorf("%w: %s", ErrSample, x)
	}
	scaled := new(big.Int).Mul(x, scale)
	if b.count == 0 {
		return Baseline{mean: scaled, variance: new(big.Int), count: 1}, nil
	}
	w := big.NewInt(int64(weight))
	diff := new(big.Int).Sub(scaled, b.mean)
	incr := new(big.Int).Mul(diff, w)
	incr.Quo(incr, one)
	variance := new(big.Int).Mul(diff, incr) // never negative: same signs
	variance.Add(variance, b.variance)
	variance.Mul(variance, new(big.Int).Sub(one, w))
	variance.Quo(variance, one)
	return Baseline{mean: incr.Add(incr, b.mean), variance: variance, count: b.count + 1}, nil
}

// Count returns the number of samples added.
func (b Baseline) Count() uint64 { return b.count }

// Mean returns the mean in units of 1/Scale.
func (b Baseline) Mean() *big.Int { return copyOf(b.mean) }

// Variance returns the variance in units of 1/Scale^2.
func (b Baseline) Variance() *big.Int { return copyOf(b.variance) }

func copyOf(v *big.Int) *big.Int {
	if v == nil {
		return new(big.Int)
	}
	return new(big.Int).Set(v)
}

// Deviation returns the standard deviation in units of 1/Scale, or the share
// minSpread of the mean when that is larger. It is 0 without a sample.
func (b Baseline) Deviation(minSpread anomaly.Score) *big.Int {
	if b.count == 0 {
		return new(big.Int)
	}
	deviation := new(big.Int).Sqrt(b.variance)
	floor := new(big.Int).Mul(b.mean, big.NewInt(int64(minSpread)))
	floor.Quo(floor, one)
	if floor.Cmp(deviation) > 0 {
		return floor
	}
	return deviation
}

// ZScore returns how many deviations x is above the mean, negative below it,
// truncated toward zero. A value that does not fit a Score is the largest or
// the smallest one. It returns false when the deviation is 0: without a
// sample, or when the samples did not vary and minSpread gives no floor.
func (b Baseline) ZScore(x *big.Int, minSpread anomaly.Score) (anomaly.Score, bool) {
	deviation := b.Deviation(minSpread)
	if deviation.Sign() == 0 {
		return 0, false
	}
	z := new(big.Int).Mul(x, scale)
	z.Sub(z, b.mean)
	z.Mul(z, one)
	z.Quo(z, deviation)
	switch {
	case z.IsInt64():
		return anomaly.Score(z.Int64()), true
	case z.Sign() > 0:
		return math.MaxInt64, true
	}
	return math.MinInt64, true
}

// Limit returns the smallest sample that is at least z deviations above the
// mean, from 0 to 2^MaxBits-1, and nil when the deviation is 0.
func (b Baseline) Limit(z, minSpread anomaly.Score) *big.Int {
	deviation := b.Deviation(minSpread)
	if deviation.Sign() == 0 {
		return nil
	}
	limit := new(big.Int).Mul(b.mean, one)
	limit.Add(limit, deviation.Mul(deviation, big.NewInt(int64(z))))
	// Div rounds down for a positive divisor, so this rounds up.
	divisor := new(big.Int).Mul(scale, one)
	limit.Neg(limit.Div(limit.Neg(limit), divisor))
	switch {
	case limit.Sign() < 0:
		return limit.SetInt64(0)
	case limit.Cmp(maxSample) > 0:
		return limit.Set(maxSample)
	}
	return limit
}
