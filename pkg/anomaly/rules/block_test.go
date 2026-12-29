package rules_test

import (
	"context"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/anomaly/anomalytest"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// blockWith is a block of total transactions of which failed failed.
func blockWith(t testing.TB, total, failed int, reorg uint64, c *anomaly.Consensus) anomaly.BlockAnalysisView {
	t.Helper()
	block := &model.Block{Number: 7, Hash: blockHash}
	var receipts []*model.Receipt
	for i := range total {
		hash := common.BigToHash(big.NewInt(int64(i + 1)))
		block.Transactions = append(block.Transactions, &model.Transaction{Hash: hash, Value: new(big.Int)})
		r := &model.Receipt{TxHash: hash, Status: model.ReceiptStatusSuccessful}
		if i < failed {
			r.Status = model.ReceiptStatusFailed
		}
		receipts = append(receipts, r)
	}
	v, err := anomaly.NewBlockAnalysisView(anomaly.BlockInput{ChainID: 1, Block: block, Receipts: receipts,
		ReorgDepth: reorg, Consensus: c})
	require.NoError(t, err)
	return v
}

// signed is consensus of validators 1..total of which 1..signers signed.
func signed(total, signers int, round uint32) *anomaly.Consensus {
	c := &anomaly.Consensus{Round: round}
	for i := 1; i <= total; i++ {
		c.Validators = append(c.Validators, addr(i))
	}
	c.Signers = append(c.Signers, c.Validators[:signers]...)
	return c
}

// blockFinding is what the tests compare of a finding about a block.
type blockFinding struct {
	severity anomaly.Severity
	score    string
	evidence int
	omitted  uint
}

func judge(t testing.TB, d anomaly.Detector, v anomaly.BlockAnalysisView) []blockFinding {
	t.Helper()
	r, err := anomaly.NewRegistry(d)
	require.NoError(t, err)
	got, err := r.Analyze(context.Background(), v)
	require.NoError(t, err)
	out := []blockFinding{}
	for _, f := range got {
		assert.Empty(t, f.Subject())
		assert.Equal(t, d.ID(), f.RuleKey())
		out = append(out, blockFinding{f.Severity(), f.Score().String(), len(f.Evidence()), f.OmittedEvidence()})
	}
	return out
}

func TestDeepReorg(t *testing.T) {
	d, err := rules.NewDeepReorg(rules.DefaultDeepReorgSettings())
	require.NoError(t, err)
	for depth, want := range map[uint64][]blockFinding{
		0: {}, 3: {},
		4: {{anomaly.SeverityHigh, "1.000000", 1, 0}},
		6: {{anomaly.SeverityHigh, "1.500000", 1, 0}},
	} {
		assert.Equal(t, want, judge(t, d, blockWith(t, 0, 0, depth, nil)), "depth %d", depth)
	}
}

func TestFailedTransactions(t *testing.T) {
	d, err := rules.NewFailedTransactions(rules.DefaultFailedTransactionsSettings())
	require.NoError(t, err)
	found := func(score string, evidence int, omitted uint) []blockFinding {
		return []blockFinding{{anomaly.SeverityMedium, score, evidence, omitted}}
	}
	for _, tt := range []struct {
		total, failed int
		want          []blockFinding
	}{
		{0, 0, []blockFinding{}},
		{19, 19, []blockFinding{}}, // too few transactions
		{20, 17, []blockFinding{}},
		{20, 18, found("0.900000", 18, 0)},
		{20, 20, found("1.000000", 20, 0)},
		{1000, 899, []blockFinding{}},
		{1000, 900, found("0.900000", rules.MaxEvidence, 900-rules.MaxEvidence)},
	} {
		assert.Equal(t, tt.want, judge(t, d, blockWith(t, tt.total, tt.failed, 0, nil)), "%d of %d", tt.failed, tt.total)
	}
}

func TestLowParticipation(t *testing.T) {
	d, err := rules.NewLowParticipation(rules.DefaultLowParticipationSettings())
	require.NoError(t, err)
	found := func(score string) []blockFinding { return []blockFinding{{anomaly.SeverityMedium, score, 1, 0}} }
	repeated := signed(100, 66, 0)
	repeated.Signers = append(repeated.Signers, repeated.Signers[0], addr(500)) // neither counts
	twice := signed(100, 67, 0)
	twice.Validators = append(twice.Validators, twice.Validators...)
	for name, tt := range map[string]struct {
		c    *anomaly.Consensus
		want []blockFinding
	}{
		"unknown":                 {nil, []blockFinding{}},
		"no validators":           {&anomaly.Consensus{Signers: []common.Address{addr(1)}}, []blockFinding{}},
		"no signers":              {signed(4, 0, 0), []blockFinding{}},
		"above":                   {signed(100, 68, 0), []blockFinding{}},
		"at":                      {signed(100, 67, 0), []blockFinding{}},
		"below":                   {signed(100, 66, 0), found("0.660000")},
		"repeats and strangers":   {repeated, found("0.660000")},
		"validators listed twice": {twice, []blockFinding{}},
		"two of three":            {signed(3, 2, 0), found("0.666666")},
	} {
		assert.Equal(t, tt.want, judge(t, d, blockWith(t, 0, 0, 0, tt.c)), name)
	}
}

func TestRoundChange(t *testing.T) {
	d, err := rules.NewRoundChange(rules.DefaultRoundChangeSettings())
	require.NoError(t, err)
	assert.Empty(t, judge(t, d, blockWith(t, 0, 0, 0, nil)))
	for round, want := range map[uint32][]blockFinding{
		0: {}, 1: {},
		2: {{anomaly.SeverityMedium, "1.000000", 1, 0}},
		5: {{anomaly.SeverityMedium, "2.500000", 1, 0}},
	} {
		assert.Equal(t, want, judge(t, d, blockWith(t, 0, 0, 0, signed(4, 3, round))), "round %d", round)
	}
}

func TestBlockRuleSettingsRefusals(t *testing.T) {
	refused := []error{}
	add := func(_ anomaly.Detector, err error) { refused = append(refused, err) }
	add(rules.NewDeepReorg(rules.DeepReorgSettings{}))
	add(rules.NewFailedTransactions(rules.FailedTransactionsSettings{MinTransactions: 0, MinPercent: 90}))
	add(rules.NewFailedTransactions(rules.FailedTransactionsSettings{MinTransactions: 1, MinPercent: 0}))
	add(rules.NewFailedTransactions(rules.FailedTransactionsSettings{MinTransactions: 1, MinPercent: 101}))
	add(rules.NewLowParticipation(rules.LowParticipationSettings{}))
	add(rules.NewLowParticipation(rules.LowParticipationSettings{MinPercent: 101}))
	add(rules.NewRoundChange(rules.RoundChangeSettings{}))
	for i, err := range refused {
		assert.ErrorIs(t, err, rules.ErrSettings, "case %d", i)
	}
}

func TestBlockRulesDeterministicAndCancelled(t *testing.T) {
	anomalytest.RequireDeterministic(t, anomalytest.Check{
		Detectors: func() []anomaly.Detector { return blockRules(t) },
		Blocks:    []anomaly.BlockAnalysisView{blockWith(t, 40, 40, 4, signed(9, 3, 2))},
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, d := range blockRules(t) {
		_, err := d.AnalyzeBlock(ctx, blockWith(t, 20, 20, 4, signed(3, 1, 2)))
		assert.ErrorIs(t, err, context.Canceled, d.ID())
	}
}

func blockRules(t testing.TB) []anomaly.Detector {
	t.Helper()
	reorg, err := rules.NewDeepReorg(rules.DefaultDeepReorgSettings())
	require.NoError(t, err)
	failed, err := rules.NewFailedTransactions(rules.DefaultFailedTransactionsSettings())
	require.NoError(t, err)
	low, err := rules.NewLowParticipation(rules.DefaultLowParticipationSettings())
	require.NoError(t, err)
	rounds, err := rules.NewRoundChange(rules.DefaultRoundChangeSettings())
	require.NoError(t, err)
	return []anomaly.Detector{reorg, failed, low, rounds}
}
