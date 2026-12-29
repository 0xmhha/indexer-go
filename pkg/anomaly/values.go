package anomaly

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
)

// ErrUnknownValue reports a category or severity that is not one of the
// constants of this package.
var ErrUnknownValue = errors.New("unknown value")

// Category groups anomalies. The values are meant to be stored and published,
// so they do not change.
type Category string

// The categories.
const (
	CategoryDeFiExploit     Category = "defi_exploit"
	CategoryConsensus       Category = "consensus"
	CategoryGovernance      Category = "governance"
	CategoryAccountBehavior Category = "account_behavior"
	CategoryNetworkDoS      Category = "network_dos"
)

func (c Category) valid() bool {
	switch c {
	case CategoryDeFiExploit, CategoryConsensus, CategoryGovernance, CategoryAccountBehavior, CategoryNetworkDoS:
		return true
	}
	return false
}

// Severity says how urgent a finding is. The values are meant to be stored and
// published, so they do not change.
type Severity string

// The severities, lowest first.
const (
	SeverityInfo     Severity = "info"
	SeverityLow      Severity = "low"
	SeverityMedium   Severity = "medium"
	SeverityHigh     Severity = "high"
	SeverityCritical Severity = "critical"
)

func (s Severity) valid() bool {
	switch s {
	case SeverityInfo, SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical:
		return true
	}
	return false
}

// ScoreScale is the Score of 1.
const ScoreScale = 1_000_000

// Score is a fixed-point number with six decimals. What it measures is up to
// the detector that reports it.
type Score int64

// ErrScore reports a ratio that has no Score: an operand is missing, the
// denominator is zero or the result does not fit.
var ErrScore = errors.New("score out of range")

// ScoreRatio returns num/den as a Score, truncated toward zero. It does not
// change its arguments.
func ScoreRatio(num, den *big.Int) (Score, error) {
	if num == nil || den == nil || den.Sign() == 0 {
		return 0, fmt.Errorf("%w: missing operand or zero denominator", ErrScore)
	}
	q := new(big.Int).Mul(num, big.NewInt(ScoreScale))
	q.Quo(q, den)
	if !q.IsInt64() {
		return 0, fmt.Errorf("%w: %s/%s", ErrScore, num, den)
	}
	return Score(q.Int64()), nil
}

// String writes the score with its six decimals, such as "-0.500000".
func (s Score) String() string {
	sign, v := "", uint64(s)
	if s < 0 {
		sign, v = "-", -v // two's complement magnitude, also of the minimum
	}
	frac := strconv.FormatUint(v%ScoreScale+ScoreScale, 10)[1:]
	return sign + strconv.FormatUint(v/ScoreScale, 10) + "." + frac
}

// MarshalText writes the score as String does, so that readers of JSON do not
// round it.
func (s Score) MarshalText() ([]byte, error) { return []byte(s.String()), nil }
