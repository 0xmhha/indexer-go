package rules

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// LowParticipationSettings say when too few validators signed.
type LowParticipationSettings struct {
	// MinPercent is the share of validators, from 1 to 100, below which the
	// signers of a block are reported.
	MinPercent int
}

// DefaultLowParticipationSettings report blocks that less than 67 percent of
// the validators signed.
func DefaultLowParticipationSettings() LowParticipationSettings {
	return LowParticipationSettings{MinPercent: 67}
}

// LowParticipation reports blocks that few validators signed.
//
// The rule: the view knows the block's consensus, with validators and at least
// one signer, and the signers are less than MinPercent of the validators. Each
// validator counts once, and a signer that is no validator not at all. There
// is one finding about the block, medium. Its score is the signers over the
// validators, so lower is worse, and its evidence the block.
//
// A view without consensus, validators or signers says nothing: a block
// without a single signature has no record, such as the first block of a
// chain. A chain that needs more signatures than MinPercent to accept a block
// never gets a finding from the signatures it accepted, unless the threshold
// is raised. It also reports ordinary downtime of validators, and small sets
// whose quorum is below the threshold, such as 2 of 3.
type LowParticipation struct{ minPercent int }

// NewLowParticipation makes the detector.
func NewLowParticipation(s LowParticipationSettings) (*LowParticipation, error) {
	if s.MinPercent < 1 || s.MinPercent > 100 {
		return nil, fmt.Errorf("%w: %d percent of the validators", ErrSettings, s.MinPercent)
	}
	return &LowParticipation{minPercent: s.MinPercent}, nil
}

// ID returns "low-participation".
func (*LowParticipation) ID() string { return "low-participation" }

// Version returns the version of the rule.
func (*LowParticipation) Version() string { return version }

// Category returns anomaly.CategoryConsensus.
func (*LowParticipation) Category() anomaly.Category { return anomaly.CategoryConsensus }

// AnalyzeBlock judges who signed the block.
func (d *LowParticipation) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	c, ok := view.Consensus()
	if err := ctx.Err(); err != nil || !ok {
		return nil, err
	}
	validators := make(map[common.Address]bool, len(c.Validators))
	for _, v := range c.Validators {
		validators[v] = true
	}
	signers := map[common.Address]bool{}
	for _, s := range c.Signers {
		if validators[s] {
			signers[s] = true
		}
	}
	if len(signers) == 0 || len(signers)*100 >= d.minPercent*len(validators) {
		return nil, nil
	}
	return blockFinding(view, d, judgement{
		severity: anomaly.SeverityMedium,
		score:    ratio(big.NewInt(int64(len(signers))), big.NewInt(int64(len(validators)))),
		evidence: ofBlock(view),
	})
}

// RoundChangeSettings say how many failed rounds are unusual.
type RoundChangeSettings struct {
	// MinRounds is the smallest number of failed rounds reported, 1 or more.
	MinRounds uint32
}

// DefaultRoundChangeSettings report blocks that needed more than one round
// change.
func DefaultRoundChangeSettings() RoundChangeSettings { return RoundChangeSettings{MinRounds: 2} }

// RoundChange reports blocks that were agreed on only after several rounds.
//
// The rule: the view knows the block's consensus and MinRounds rounds or more
// failed before the block was agreed. There is one finding about the block,
// medium. Its score is the failed rounds over MinRounds and its evidence the
// block.
//
// It misses single round changes, however many blocks have one, and chains
// whose view carries no consensus. It also reports a proposer that was
// restarting and ordinary network delay.
type RoundChange struct{ minRounds uint32 }

// NewRoundChange makes the detector.
func NewRoundChange(s RoundChangeSettings) (*RoundChange, error) {
	if s.MinRounds == 0 {
		return nil, fmt.Errorf("%w: every block has 0 failed rounds or more", ErrSettings)
	}
	return &RoundChange{minRounds: s.MinRounds}, nil
}

// ID returns "round-change".
func (*RoundChange) ID() string { return "round-change" }

// Version returns the version of the rule.
func (*RoundChange) Version() string { return version }

// Category returns anomaly.CategoryConsensus.
func (*RoundChange) Category() anomaly.Category { return anomaly.CategoryConsensus }

// AnalyzeBlock judges the block's round.
func (d *RoundChange) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	c, ok := view.Consensus()
	if err := ctx.Err(); err != nil || !ok || c.Round < d.minRounds {
		return nil, err
	}
	return blockFinding(view, d, judgement{
		severity: anomaly.SeverityMedium,
		score:    ratio(big.NewInt(int64(c.Round)), big.NewInt(int64(d.minRounds))),
		evidence: ofBlock(view),
	})
}
