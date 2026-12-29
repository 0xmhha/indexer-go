package rules

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// LargeMintSettings say what a large mint is. Amounts are in a token's base
// units: the logs carry neither its decimals nor its price.
type LargeMintSettings struct {
	// Thresholds are the smallest large amounts by token contract.
	Thresholds map[common.Address]*big.Int
	// AnyToken, when not nil, is the threshold of the tokens that Thresholds
	// does not list. Base units of different tokens do not compare, so it
	// only suits chains whose tokens share their decimals.
	AnyToken *big.Int
}

// DefaultLargeMintSettings list no token and no threshold for others, since
// none holds for every token. NewLargeMint refuses them until one is set.
func DefaultLargeMintSettings() LargeMintSettings {
	return LargeMintSettings{Thresholds: map[common.Address]*big.Int{}}
}

// LargeMint reports tokens of which a block mints a large amount.
//
// The rule: the ERC-20 Transfer logs from the zero address that the successful
// transactions of a block have for one token add up to its threshold or more.
// There is one finding per token, high. Its score is the sum over the
// threshold, the largest score when that does not fit, and its evidence the
// minting logs, the largest ones when they exceed MaxEvidence.
//
// It misses tokens without a threshold, mints spread over several blocks,
// balances that grow without a Transfer from zero, and ERC-721 and ERC-1155
// tokens. A contract that mints and logs its own event as well, as some system
// contracts do, is counted by its Transfer log alone.
//
// It also reports planned issuance, the first supply of a token, bridges and
// wrapped coins that mint what was deposited, flash mints that are burned in
// the same transaction, and tokens that log mints without minting.
type LargeMint struct {
	thresholds map[common.Address]*big.Int
	anyToken   *big.Int
}

// NewLargeMint makes the detector. It copies the settings.
func NewLargeMint(s LargeMintSettings) (*LargeMint, error) {
	d := &LargeMint{thresholds: make(map[common.Address]*big.Int, len(s.Thresholds))}
	for token, t := range s.Thresholds {
		if token == (common.Address{}) || t == nil || t.Sign() <= 0 {
			return nil, fmt.Errorf("%w: a threshold needs a token and a positive amount", ErrSettings)
		}
		d.thresholds[token] = new(big.Int).Set(t)
	}
	if s.AnyToken != nil {
		if s.AnyToken.Sign() <= 0 {
			return nil, fmt.Errorf("%w: threshold %s", ErrSettings, s.AnyToken)
		}
		d.anyToken = new(big.Int).Set(s.AnyToken)
	}
	if len(d.thresholds) == 0 && d.anyToken == nil {
		return nil, fmt.Errorf("%w: no threshold", ErrSettings)
	}
	return d, nil
}

// ID returns "large-mint".
func (*LargeMint) ID() string { return "large-mint" }

// Version returns the version of the rule.
func (*LargeMint) Version() string { return version }

// Category returns anomaly.CategoryGovernance.
func (*LargeMint) Category() anomaly.Category { return anomaly.CategoryGovernance }

type mintState struct {
	transferAmounts
	threshold *big.Int
}

// transferAmounts is the sum of the amounts that the logs of one token move,
// with the largest of those logs.
type transferAmounts struct {
	sum     *big.Int
	largest []amountLog // at most MaxEvidence
	omitted uint
}

type amountLog struct {
	value *big.Int
	index uint
}

// add counts the amount and keeps the largest logs, the earlier of equal ones.
func (m *transferAmounts) add(value *big.Int, index uint) {
	m.sum.Add(m.sum, value)
	if len(m.largest) < MaxEvidence {
		m.largest = append(m.largest, amountLog{value, index})
		return
	}
	m.omitted++
	least := 0
	for i, k := range m.largest {
		if c := k.value.Cmp(m.largest[least].value); c < 0 || c == 0 && k.index > m.largest[least].index {
			least = i
		}
	}
	if value.Cmp(m.largest[least].value) > 0 {
		m.largest[least] = amountLog{value, index}
	}
}

func (m *transferAmounts) evidence(view anomaly.BlockAnalysisView) evidence {
	e := evidence{omitted: m.omitted}
	for _, k := range m.largest {
		e.refs = append(e.refs, anomaly.LogEvidence(view.Hash(), k.index))
	}
	return e
}

// AnalyzeBlock judges the block's mints.
func (d *LargeMint) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	tokens := map[common.Address]*mintState{}
	err := forEachLog(ctx, view, func(_ anomaly.Transaction, l model.Log) {
		from, _, value, ok := readERC20(l, transferTopic)
		if !ok || from != (common.Address{}) || value.Sign() == 0 {
			return
		}
		m := tokens[l.Address]
		if m == nil {
			threshold := d.thresholds[l.Address]
			if threshold == nil {
				threshold = d.anyToken
			}
			if threshold == nil {
				return
			}
			m = &mintState{transferAmounts: transferAmounts{sum: new(big.Int)}, threshold: threshold}
			tokens[l.Address] = m
		}
		m.add(value, l.Index)
	})
	if err != nil {
		return nil, err
	}
	return findings(view, d, tokens, func(m *mintState) (judgement, bool) {
		return judgement{severity: anomaly.SeverityHigh, score: ratio(m.sum, m.threshold), evidence: m.evidence(view)},
			m.sum.Cmp(m.threshold) >= 0
	})
}
