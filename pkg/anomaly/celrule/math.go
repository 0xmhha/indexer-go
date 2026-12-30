package celrule

import (
	"math"
	"math/big"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// average is the mean of window rounded down, 0 for an empty one.
func average(window []*big.Int) *big.Int {
	sum := new(big.Int)
	if len(window) == 0 {
		return sum
	}
	for _, v := range window {
		sum.Add(sum, v)
	}
	return sum.Quo(sum, big.NewInt(int64(len(window))))
}

// zScore is how many population standard deviations x is above the mean of
// window, in millionths, truncated toward zero; 0 when the values did not
// vary. With n values of sum S and sum of squares Q and D = n*x - S, V = n*Q -
// S*S it is the sign of D times the integer square root of D*D*10^12/V.
func zScore(x *big.Int, window []*big.Int) anomaly.Score {
	n := big.NewInt(int64(len(window)))
	sum, squares := new(big.Int), new(big.Int)
	for _, v := range window {
		sum.Add(sum, v)
		squares.Add(squares, new(big.Int).Mul(v, v))
	}
	spread := new(big.Int).Mul(n, squares)
	spread.Sub(spread, new(big.Int).Mul(sum, sum))
	if spread.Sign() <= 0 {
		return 0
	}
	diff := new(big.Int).Mul(n, x)
	diff.Sub(diff, sum)
	scale := big.NewInt(anomaly.ScoreScale)
	z := new(big.Int).Mul(diff, diff)
	z.Mul(z, scale.Mul(scale, scale))
	z.Sqrt(z.Quo(z, spread))
	if diff.Sign() < 0 {
		z.Neg(z)
	}
	switch {
	case z.IsInt64():
		return anomaly.Score(z.Int64())
	case z.Sign() > 0:
		return math.MaxInt64
	}
	return math.MinInt64
}
