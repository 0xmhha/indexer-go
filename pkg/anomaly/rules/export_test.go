package rules

import (
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// State writes what the detector judges the next block by.
func (d *TransferSurge) State() string {
	tokens := make([]common.Address, 0, len(d.tokens))
	for a := range d.tokens {
		tokens = append(tokens, a)
	}
	slices.SortFunc(tokens, common.Address.Cmp)
	var out strings.Builder
	for _, a := range tokens {
		b := d.tokens[a]
		fmt.Fprintf(&out, "%s n=%d mean=%s variance=%s\n", a, b.Count(), b.Mean(), b.Variance())
	}
	return out.String()
}

// LargestSilent is the largest amount of the token that the next block can move
// without a finding, for a token that is judged and has a deviation.
func (d *TransferSurge) LargestSilent(token common.Address) *big.Int {
	limit := d.tokens[token].Limit(d.minZScore, d.minSpread)
	return limit.Sub(limit, big.NewInt(1))
}

// BreakWeight makes every further update of a baseline fail.
func (d *TransferSurge) BreakWeight() { d.weight = 0 }

// HistoryLen is the number of blocks the detector can take back.
func (d *TransferSurge) HistoryLen() int { return len(d.history) }

// SetLearnZScore sets k without the constructor's check, to measure it.
func (d *TransferSurge) SetLearnZScore(k anomaly.Score) { d.learnZScore = k }
