package rules

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/anomaly/baseline"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// The bounds of a TransferSurge. The detector keeps one baseline per listed
// token and, for each block of its history, the earlier baselines of the
// tokens that moved in it: at most MaxSurgeTokens times MaxSurgeHistory of
// them. With both at the maximum and every token moving in every block, one
// detector was measured to hold about 260 MB, 330 MB with the largest amounts,
// and to take 3 to 6 ms a block.
const (
	MaxSurgeTokens  = 1024
	MaxSurgeHistory = 1024
)

var maxAmount = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), baseline.MaxBits), big.NewInt(1))

// TransferSurgeSettings say which tokens TransferSurge watches and what a
// surge is.
type TransferSurgeSettings struct {
	// Tokens are the watched token contracts, 1 to MaxSurgeTokens, each with
	// the smallest amount of a block, in base units, that is ever reported.
	Tokens map[common.Address]*big.Int
	// Weight is that of the latest block in the baseline, above 0 and below 1.
	Weight anomaly.Score
	// MinZScore is the smallest number of deviations above the mean that is a
	// surge, above 0.
	MinZScore anomaly.Score
	// LearnZScore is k: a sample of a judged token joins the baseline cut to
	// the mean plus or minus k deviations. It is separate from MinZScore, and
	// k*k has to be above 1/(1-Weight): with a smaller k the variance can only
	// shrink, down to the floor of MinSpread, whatever the blocks move.
	LearnZScore anomaly.Score
	// MinSpread is the share of the mean that the deviation is at least, so
	// that a token whose amounts hardly vary is not reported for a small
	// change. 0 or more; with 0, amounts that did not vary at all give no
	// finding.
	MinSpread anomaly.Score
	// MinSamples is the number of blocks with transfers of a token that are
	// read before it is judged, 2 or more.
	MinSamples int
	// History is the number of blocks that Rewind can take back, 1 to
	// MaxSurgeHistory. Memory grows with it times the tokens that move in a
	// block; see MaxSurgeHistory.
	History int
}

// DefaultTransferSurgeSettings list no token. Otherwise they report 6
// deviations, of at least a tenth of the mean, after 30 blocks with a weight
// of 0.1 for the latest one, learn a sample cut to 2 deviations, and take 128
// blocks back. LearnZScore was chosen on synthetic noise; none of the numbers
// is tuned on data of a real chain. NewTransferSurge refuses them until a token
// is listed.
func DefaultTransferSurgeSettings() TransferSurgeSettings {
	return TransferSurgeSettings{
		Tokens: map[common.Address]*big.Int{},
		Weight: anomaly.ScoreScale / 10, MinZScore: 6 * anomaly.ScoreScale, MinSpread: anomaly.ScoreScale / 10,
		LearnZScore: 2 * anomaly.ScoreScale, MinSamples: 30, History: 128,
	}
}

// TransferSurge reports watched tokens of which a block moves far more than
// blocks usually do. It is an anomaly.Rewinder.
//
// The sample of a token in a block is the sum of its ERC-20 Transfer logs in
// successful transactions that move a positive amount between two different
// accounts: mints, burns and transfers to the sender itself do not count. A
// sum of 2^256 or more counts as 2^256-1. A block without such a transfer is
// no sample, so quiet blocks do not lower the baseline. The amount and not the
// number of transfers is measured: anyone can add transfers of nothing to a
// token, and one large transfer does not change a number.
//
// The rule: the token has MinSamples earlier samples or more, the sample is
// MinZScore deviations or more above the mean of those, and it is at least the
// token's amount in Tokens. The baseline is that of package baseline with
// Weight, and the deviation at least MinSpread of the mean. There is one
// finding per token, medium. Its score is the z-score and its evidence the
// counted logs, the largest ones when they exceed MaxEvidence.
//
// A sample is judged before it joins the baseline, since a surge would
// otherwise raise the deviation it is measured by. Once a token is judged,
// every sample joins cut to LearnZScore deviations on either side of the mean,
// so that neither a large nor a tiny one moves the baseline far. A lasting new
// level is still learned: with the default settings, 3 times the usual amount
// is reported for 12 blocks and 10 times for 25. Before the token is judged
// nothing is cut: a large sample among the first MinSamples hides surges until
// its weight has faded.
//
// Only listed tokens are kept, so tokens and logs that others create take no
// place and cannot make a finding about a listed token: its logs come from its
// own contract. Holders of a listed token can still steer the rule, with the
// default settings as follows.
//   - Amounts just below the report limit, block after block, raise it by
//     about 12 percent a block in the long run: tenfold in some 20 blocks.
//   - Tiny amounts in separate blocks lower the mean and widen the deviation.
//     After 10 blocks of 1 unit, a move of twice the usual amount is no longer
//     reported. The smallest amount in Tokens bounds what is reported, not
//     this.
//   - A small balance moved back and forth within one block makes any sum, and
//     so a finding about a surge that moved nothing on balance.
//
// Amounts with a heavy tail are reported often: of log-normal amounts with a
// sigma of 1 about 3 blocks in 100, with a sigma of 2 about 9.
//
// It also reports treasury and exchange moves, airdrops, bridge releases and
// the first busy block after a quiet time.
//
// It misses tokens that are not listed, amounts below the token's smallest
// one, a drain split over blocks, mints and burns, ERC-721 and ERC-1155
// tokens, and everything before MinSamples.
type TransferSurge struct {
	amounts                      map[common.Address]*big.Int
	weight, minZScore, minSpread anomaly.Score
	learnZScore                  anomaly.Score
	minSamples                   uint64
	maxHistory                   int

	tokens  map[common.Address]baseline.Baseline
	history []surgeBlock // the latest blocks read, oldest first, without gaps
	tip     surgeTip     // the last block read
	trimmed bool         // history lost its oldest blocks
}

// surgeTip is the last block read; seen is false before the first one.
type surgeTip struct {
	seen   bool
	number uint64
	hash   common.Hash
}

// surgeBlock is what taking a block back needs.
type surgeBlock struct {
	number uint64
	parent common.Hash
	before []surgeToken // of the tokens the block changed
}

type surgeToken struct {
	token    common.Address
	baseline baseline.Baseline // without a sample when the token had none
}

// NewTransferSurge makes a detector that has read nothing. It copies the
// settings.
func NewTransferSurge(s TransferSurgeSettings) (*TransferSurge, error) {
	switch {
	case len(s.Tokens) == 0 || len(s.Tokens) > MaxSurgeTokens:
		return nil, fmt.Errorf("%w: %d tokens, not 1 to %d", ErrSettings, len(s.Tokens), MaxSurgeTokens)
	case s.Weight <= 0 || s.Weight >= anomaly.ScoreScale:
		return nil, fmt.Errorf("%w: weight %s", ErrSettings, s.Weight)
	case s.MinZScore <= 0:
		return nil, fmt.Errorf("%w: z-score %s", ErrSettings, s.MinZScore)
	case !varianceCanGrow(s.LearnZScore, s.Weight):
		return nil, fmt.Errorf("%w: learning z-score %s with weight %s: its square is not above 1/(1-weight)",
			ErrSettings, s.LearnZScore, s.Weight)
	case s.MinSpread < 0:
		return nil, fmt.Errorf("%w: spread %s", ErrSettings, s.MinSpread)
	case s.MinSamples < 2:
		return nil, fmt.Errorf("%w: %d samples give no deviation", ErrSettings, s.MinSamples)
	case s.History < 1 || s.History > MaxSurgeHistory:
		return nil, fmt.Errorf("%w: history of %d blocks, not 1 to %d", ErrSettings, s.History, MaxSurgeHistory)
	}
	d := &TransferSurge{
		amounts: make(map[common.Address]*big.Int, len(s.Tokens)),
		weight:  s.Weight, minZScore: s.MinZScore, minSpread: s.MinSpread, learnZScore: s.LearnZScore,
		minSamples: uint64(s.MinSamples), maxHistory: s.History,
		tokens: map[common.Address]baseline.Baseline{},
	}
	for token, a := range s.Tokens {
		if token == (common.Address{}) || a == nil || a.Sign() <= 0 || a.Cmp(maxAmount) > 0 {
			return nil, fmt.Errorf("%w: a token needs an address and a smallest amount from 1 to 2^256-1", ErrSettings)
		}
		d.amounts[token] = new(big.Int).Set(a)
	}
	return d, nil
}

// varianceCanGrow reports whether k*k*(1-weight) > 1. A sample cut to k
// deviations changes the variance by a factor of at most (1-weight)*(1+weight*
// k*k), which is above 1 only then.
func varianceCanGrow(k, weight anomaly.Score) bool {
	if k <= 0 {
		return false
	}
	left := new(big.Int).Mul(big.NewInt(int64(k)), big.NewInt(int64(k)))
	left.Mul(left, big.NewInt(int64(anomaly.ScoreScale-weight)))
	one := big.NewInt(anomaly.ScoreScale)
	return left.Cmp(new(big.Int).Exp(one, big.NewInt(3), nil)) > 0
}

// learned is the sample that joins the baseline of a judged token: x cut to
// learnZScore deviations on either side of the mean. Without a deviation there
// is nothing to cut to.
func (d *TransferSurge) learned(usual baseline.Baseline, x *big.Int) *big.Int {
	high := usual.Limit(d.learnZScore, d.minSpread)
	switch {
	case high == nil:
		return x
	case x.Cmp(high) > 0:
		return high
	}
	if low := usual.Limit(-d.learnZScore, d.minSpread); x.Cmp(low) < 0 {
		return low
	}
	return x
}

// ID returns "transfer-surge".
func (*TransferSurge) ID() string { return "transfer-surge" }

// Version returns the version of the rule.
func (*TransferSurge) Version() string { return version }

// Category returns anomaly.CategoryDeFiExploit.
func (*TransferSurge) Category() anomaly.Category { return anomaly.CategoryDeFiExploit }

// AnalyzeBlock judges the block's transfers against the blocks before it and
// then adds them to the baselines. See anomaly.Rewinder for the order of
// blocks.
func (d *TransferSurge) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	if d.tip.seen {
		switch {
		case view.Number() == d.tip.number && view.Hash() == d.tip.hash && len(d.history) > 0:
			d.undo() // the last block again: read it as the first time
		case view.Number() != d.tip.number+1 || view.ParentHash() != d.tip.hash:
			return nil, fmt.Errorf("%w: block %d after block %d", anomaly.ErrBlockOrder, view.Number(), d.tip.number)
		}
	}
	moved, err := d.moved(ctx, view)
	if err != nil {
		return nil, err
	}

	block := surgeBlock{number: view.Number(), parent: view.ParentHash()}
	after := make(map[common.Address]baseline.Baseline, len(moved))
	var learnErr error
	found, err := findings(view, d, moved, func(m *surgeAmount) (judgement, bool) {
		usual := d.tokens[m.token]
		j := judgement{severity: anomaly.SeverityMedium}
		report, sample := false, m.sum
		if usual.Count() >= d.minSamples {
			z, ok := usual.ZScore(m.sum, d.minSpread)
			if ok && z >= d.minZScore && m.sum.Cmp(d.amounts[m.token]) >= 0 {
				j.score, j.evidence, report = z, m.evidence(view), true
			}
			sample = d.learned(usual, m.sum)
		}
		next, addErr := usual.Add(sample, d.weight)
		if addErr != nil {
			learnErr = addErr
			return j, false
		}
		block.before = append(block.before, surgeToken{m.token, usual})
		after[m.token] = next
		return j, report
	})
	if err := errors.Join(err, learnErr); err != nil {
		return nil, err
	}

	// Nothing fails from here, so a block is read whole or not at all.
	for token, b := range after {
		d.tokens[token] = b
	}
	d.tip = surgeTip{seen: true, number: view.Number(), hash: view.Hash()}
	d.history = append(d.history, block)
	if len(d.history) > d.maxHistory {
		d.history = slices.Delete(d.history, 0, 1)
		d.trimmed = true
	}
	return found, nil
}

type surgeAmount struct {
	token common.Address
	transferAmounts
}

// moved sums what the block moves of each listed token.
func (d *TransferSurge) moved(ctx context.Context, view anomaly.BlockAnalysisView) (map[common.Address]*surgeAmount, error) {
	moved := map[common.Address]*surgeAmount{}
	err := forEachLog(ctx, view, func(_ anomaly.Transaction, l model.Log) {
		if d.amounts[l.Address] == nil {
			return
		}
		from, to, value, ok := readERC20(l, transferTopic)
		if !ok || value.Sign() == 0 || from == to || from == (common.Address{}) || to == (common.Address{}) {
			return
		}
		m := moved[l.Address]
		if m == nil {
			m = &surgeAmount{token: l.Address, transferAmounts: transferAmounts{sum: new(big.Int)}}
			moved[l.Address] = m
		}
		m.add(value, l.Index)
	})
	for _, m := range moved {
		if m.sum.Cmp(maxAmount) > 0 {
			m.sum.Set(maxAmount)
		}
	}
	return moved, err
}

// Rewind forgets the blocks above height, as anomaly.Rewinder says. It can
// take back History blocks.
func (d *TransferSurge) Rewind(height uint64) error {
	if !d.tip.seen || height >= d.tip.number {
		return nil
	}
	// Every block above height has to be in the history.
	if d.trimmed && (len(d.history) == 0 || d.history[0].number-1 > height) {
		return fmt.Errorf("%w: height %d, %d blocks up to %d kept", anomaly.ErrHistory, height, len(d.history), d.tip.number)
	}
	for d.tip.seen && d.tip.number > height {
		d.undo()
	}
	return nil
}

// undo takes back the last block of the history, which is the tip.
func (d *TransferSurge) undo() {
	last := d.history[len(d.history)-1]
	d.history = slices.Delete(d.history, len(d.history)-1, len(d.history))
	for _, t := range last.before {
		if t.baseline.Count() == 0 {
			delete(d.tokens, t.token)
		} else {
			d.tokens[t.token] = t.baseline
		}
	}
	// With the whole history gone and nothing dropped before it, the detector
	// is as new.
	d.tip = surgeTip{}
	if len(d.history) > 0 || d.trimmed {
		d.tip = surgeTip{seen: true, number: last.number - 1, hash: last.parent}
	}
}
