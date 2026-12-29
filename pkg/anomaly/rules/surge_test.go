package rules_test

import (
	"context"
	"math/big"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/anomaly/anomalytest"
	"github.com/0xmhha/indexer-go/pkg/anomaly/rules"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// next builds the block after parent, or the block of height 1 when parent is
// the zero view. branch tells apart blocks of the same height and logs.
func next(t testing.TB, parent anomaly.BlockAnalysisView, branch byte, logs ...model.Log) anomaly.BlockAnalysisView {
	t.Helper()
	number := parent.Number() + 1
	hash := common.BigToHash(new(big.Int).SetUint64(number<<8 | uint64(branch)))
	txHash := common.HexToHash("0x1")
	receipt := &model.Receipt{TxHash: txHash, Status: model.ReceiptStatusSuccessful}
	for i, l := range logs {
		l.Index = uint(i)
		receipt.Logs = append(receipt.Logs, &l)
	}
	v, err := anomaly.NewBlockAnalysisView(anomaly.BlockInput{ChainID: 1,
		Block: &model.Block{Number: number, Hash: hash, ParentHash: parent.Hash(),
			Transactions: []*model.Transaction{{Hash: txHash, Value: new(big.Int)}}},
		Receipts: []*model.Receipt{receipt}})
	require.NoError(t, err)
	return v
}

// moving is a block in which token moves the amount, or nothing for 0.
func moving(token common.Address, amount int64) []model.Log {
	if amount == 0 {
		return nil
	}
	return []model.Log{transfer(token, addr(1), addr(2), big.NewInt(amount))}
}

// chain extends parent with one block for each amount of tokenA.
func chain(t testing.TB, parent anomaly.BlockAnalysisView, branch byte, amounts ...int64) []anomaly.BlockAnalysisView {
	t.Helper()
	var out []anomaly.BlockAnalysisView
	for _, a := range amounts {
		parent = next(t, parent, branch, moving(tokenA, a)...)
		out = append(out, parent)
	}
	return out
}

// steady is n amounts around 1000.
func steady(n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = 1000 + int64(i%5)*10
	}
	return out
}

var tokenC = addr(0xc7)

func surgeSettings() rules.TransferSurgeSettings {
	s := rules.DefaultTransferSurgeSettings()
	s.Tokens = map[common.Address]*big.Int{tokenA: big.NewInt(100), tokenB: big.NewInt(100)}
	s.MinSamples = 5
	return s
}

func surge(t testing.TB, change func(*rules.TransferSurgeSettings)) *rules.TransferSurge {
	t.Helper()
	s := surgeSettings()
	if change != nil {
		change(&s)
	}
	d, err := rules.NewTransferSurge(s)
	require.NoError(t, err)
	return d
}

// run reads the blocks and returns the heights at which there was a finding.
func run(t testing.TB, d anomaly.Detector, blocks []anomaly.BlockAnalysisView) []uint64 {
	t.Helper()
	heights := []uint64{}
	for _, b := range blocks {
		got, err := d.AnalyzeBlock(context.Background(), b)
		require.NoError(t, err)
		for range got {
			heights = append(heights, b.Number())
		}
	}
	return heights
}

var none anomaly.BlockAnalysisView

func TestTransferSurge(t *testing.T) {
	with := func(warm int, last ...int64) []int64 { return append(steady(warm), last...) }
	constant := []int64{500, 500, 500, 500, 500, 500}
	for name, tt := range map[string]struct {
		change  func(*rules.TransferSurgeSettings)
		amounts []int64
		want    []uint64
	}{
		"surge":                       {amounts: with(10, 100_000), want: []uint64{11}},
		"nothing unusual":             {amounts: with(30), want: []uint64{}},
		"a fall":                      {amounts: with(10, 1), want: []uint64{}},
		"first block":                 {amounts: []int64{1_000_000}, want: []uint64{}},
		"not warm":                    {amounts: with(4, 100_000), want: []uint64{}},
		"just warm":                   {amounts: with(5, 100_000), want: []uint64{6}},
		"blocks without are no value": {amounts: []int64{1000, 0, 1010, 0, 1020, 0, 1000, 0, 0, 100_000}, want: []uint64{}},
		"constant, floor of a tenth":  {amounts: append(constant, 801), want: []uint64{7}},
		"constant, below the floor":   {amounts: append(constant, 799), want: []uint64{}},
		"constant, at the threshold":  {amounts: append(constant, 800), want: []uint64{7}},
		"constant, no floor": {change: func(s *rules.TransferSurgeSettings) { s.MinSpread = 0 },
			amounts: append(constant, 1_000_000), want: []uint64{}},
		"below the smallest amount": {change: func(s *rules.TransferSurgeSettings) { s.Tokens[tokenA] = big.NewInt(100_001) },
			amounts: with(10, 100_000), want: []uint64{}},
		"at the smallest amount": {change: func(s *rules.TransferSurgeSettings) { s.Tokens[tokenA] = big.NewInt(100_000) },
			amounts: with(10, 100_000), want: []uint64{11}},
		// The first surge enters the baseline cut, so it does not hide the next.
		"a second surge": {amounts: with(10, 100_000, 1000, 100_000), want: []uint64{11, 13}},
		// A new level is learned: it is reported for some blocks and then not.
		"new level": {amounts: with(10, repeat(3000, 40)...),
			want: []uint64{11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22}},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tt.want, run(t, surge(t, tt.change), chain(t, none, 0, tt.amounts...)))
		})
	}
}

func repeat(v int64, n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func TestTransferSurgeFinding(t *testing.T) {
	d := surge(t, func(s *rules.TransferSurgeSettings) { s.MinSpread = 100_000 })
	blocks := chain(t, none, 0, repeat(500, 6)...)
	run(t, d, blocks)
	var logs []model.Log
	for range rules.MaxEvidence + 3 {
		logs = append(logs, transfer(tokenA, addr(1), addr(2), big.NewInt(100)))
	}
	got, err := d.AnalyzeBlock(context.Background(), next(t, blocks[5], 0, logs...))
	require.NoError(t, err)
	require.Len(t, got, 1)
	f := got[0]
	assert.Equal(t, "transfer-surge", f.DetectorID())
	assert.Equal(t, "transfer-surge", f.RuleKey())
	assert.Equal(t, anomaly.CategoryDeFiExploit, f.Category())
	assert.Equal(t, anomaly.SeverityMedium, f.Severity())
	assert.Equal(t, "60.000000", f.Score().String()) // (3500-500)/50
	assert.Equal(t, anomaly.AddressSubject(tokenA).String(), f.Subject())
	assert.Len(t, f.Evidence(), rules.MaxEvidence)
	assert.Equal(t, uint(3), f.OmittedEvidence())
}

// Only transfers of a listed token between two accounts count.
func TestTransferSurgeCounts(t *testing.T) {
	big1 := big.NewInt(1_000_000)
	d := surge(t, nil)
	blocks := chain(t, none, 0, steady(10)...)
	run(t, d, blocks)
	before := d.State()
	require.NotEmpty(t, before)
	ignored := []model.Log{
		transfer(tokenA, common.Address{}, addr(2), big1), // mint
		transfer(tokenA, addr(1), common.Address{}, big1), // burn
		transfer(tokenA, addr(1), addr(1), big1),          // to itself
		transfer(tokenA, addr(1), addr(2), new(big.Int)),  // nothing
		transfer(addr(0x77), addr(1), addr(2), big1),      // not listed
		approval(tokenA, addr(1), addr(2), big1),          // another event
		logOf(tokenA, word(big1), transferTopic, topic(addr(1))),
	}
	got, err := d.AnalyzeBlock(context.Background(), next(t, blocks[9], 0, ignored...))
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Equal(t, before, d.State())
}

// Amounts of one block that add up past 256 bits count as the largest one.
func TestTransferSurgeSaturates(t *testing.T) {
	d := surge(t, nil)
	blocks := chain(t, none, 0, steady(10)...)
	run(t, d, blocks)
	huge := transfer(tokenA, addr(1), addr(2), maxUint256)
	got, err := d.AnalyzeBlock(context.Background(), next(t, blocks[9], 0, huge, huge))
	require.NoError(t, err)
	require.Len(t, got, 1)

	// Before the token is judged, nothing cuts the sample.
	cold, one := surge(t, nil), surge(t, nil)
	run(t, cold, []anomaly.BlockAnalysisView{next(t, none, 0, huge, huge)})
	run(t, one, []anomaly.BlockAnalysisView{next(t, none, 0, huge)})
	assert.Equal(t, one.State(), cold.State())
}

func TestTransferSurgeOrder(t *testing.T) {
	d := surge(t, nil)
	blocks := chain(t, none, 0, steady(10)...)
	run(t, d, blocks[:6])
	before := d.State()
	for name, b := range map[string]anomaly.BlockAnalysisView{
		"gap":          blocks[7],
		"older":        blocks[3],
		"other parent": next(t, chain(t, blocks[4], 9, 5)[0], 9),
		"wrong number": numbered(t, blocks[5], blocks[5].Number()+2),
		"same height":  chain(t, blocks[4], 9, 5)[0],
	} {
		_, err := d.AnalyzeBlock(context.Background(), b)
		assert.ErrorIs(t, err, anomaly.ErrBlockOrder, name)
		assert.Equal(t, before, d.State(), name)
	}
	// The same block again counts once and gives the same answer.
	surgeBlock := next(t, blocks[5], 0, moving(tokenA, 100_000)...)
	first, err := d.AnalyzeBlock(context.Background(), surgeBlock)
	require.NoError(t, err)
	state := d.State()
	again, err := d.AnalyzeBlock(context.Background(), surgeBlock)
	require.NoError(t, err)
	require.Len(t, first, 1)
	assert.Equal(t, first, again)
	assert.Equal(t, state, d.State())
}

// numbered is a block of the height that names parent as its parent.
func numbered(t testing.TB, parent anomaly.BlockAnalysisView, number uint64) anomaly.BlockAnalysisView {
	t.Helper()
	v, err := anomaly.NewBlockAnalysisView(anomaly.BlockInput{ChainID: 1,
		Block: &model.Block{Number: number, Hash: common.HexToHash("0xabc"), ParentHash: parent.Hash()}})
	require.NoError(t, err)
	return v
}

// A cancelled call changes nothing that a retry would see.
func TestTransferSurgeCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d, twin := surge(t, nil), surge(t, nil)
	blocks := chain(t, none, 0, steady(10)...)
	run(t, d, blocks[:9])
	run(t, twin, blocks)
	_, err := d.AnalyzeBlock(ctx, blocks[9])
	require.ErrorIs(t, err, context.Canceled)
	run(t, d, blocks[9:])
	_, err = d.AnalyzeBlock(ctx, blocks[9]) // of the latest block
	require.ErrorIs(t, err, context.Canceled)
	run(t, d, blocks[9:])
	assert.Equal(t, twin.State(), d.State())
}

// Going back to every height and reading another branch gives the state of a
// detector that only saw that branch.
func TestTransferSurgeRewind(t *testing.T) {
	const length = 40
	main := chain(t, none, 0, steady(length)...)
	other := func(k int) []anomaly.BlockAnalysisView {
		parent := none
		if k > 0 {
			parent = main[k-1]
		}
		return chain(t, parent, 1, 3000, 0, 3100, 90_000, 2900, 3000, 3200)
	}
	found := 0
	for k := 0; k <= length; k++ {
		d, fresh := surge(t, nil), surge(t, nil)
		run(t, d, main)
		height := uint64(k) // main[k-1] has height k
		require.NoError(t, d.Rewind(height))
		run(t, fresh, main[:k])
		require.Equal(t, fresh.State(), d.State(), "back to %d", height)
		want := run(t, fresh, other(k))
		found += len(want)
		require.Equal(t, want, run(t, d, other(k)), "branch at %d", height)
		require.NotEmpty(t, fresh.State())
		require.Equal(t, fresh.State(), d.State(), "branch at %d", height)
	}
	require.NotZero(t, found, "the branches must show what the state is for")
}

func TestTransferSurgeHistory(t *testing.T) {
	short := func(s *rules.TransferSurgeSettings) { s.History = 4 }
	blocks := chain(t, none, 0, steady(20)...)
	d := surge(t, short)
	run(t, d, blocks)
	assert.Equal(t, 4, d.HistoryLen())
	require.NoError(t, d.Rewind(25), "nothing above")
	require.NoError(t, d.Rewind(20))

	before := d.State()
	require.ErrorIs(t, d.Rewind(15), anomaly.ErrHistory)
	assert.Equal(t, before, d.State(), "a refusal changes nothing")
	assert.Equal(t, 4, d.HistoryLen())

	require.NoError(t, d.Rewind(16))
	fresh := surge(t, nil)
	run(t, fresh, blocks[:16])
	assert.Equal(t, fresh.State(), d.State())
	// The same height again, with the history emptied and older blocks dropped.
	require.Zero(t, d.HistoryLen())
	require.NoError(t, d.Rewind(16))
	assert.Equal(t, fresh.State(), d.State())
	require.ErrorIs(t, d.Rewind(15), anomaly.ErrHistory)

	// The block at the height gone back to is beyond the history.
	_, err := d.AnalyzeBlock(context.Background(), blocks[15])
	require.ErrorIs(t, err, anomaly.ErrBlockOrder)
	_, err = d.AnalyzeBlock(context.Background(), chain(t, none, 0, steady(17)...)[16])
	require.NoError(t, err)

	// While nothing was dropped, everything can be forgotten.
	d = surge(t, nil)
	run(t, d, blocks[5:10])
	require.NoError(t, d.Rewind(0))
	assert.Empty(t, d.State())
	run(t, d, blocks[:3]) // any block starts again
}

func TestTransferSurgeSettingsRefusals(t *testing.T) {
	for name, change := range map[string]func(*rules.TransferSurgeSettings){
		"no tokens":        func(s *rules.TransferSurgeSettings) { s.Tokens = nil },
		"zero token":       func(s *rules.TransferSurgeSettings) { s.Tokens[common.Address{}] = big.NewInt(1) },
		"no amount":        func(s *rules.TransferSurgeSettings) { s.Tokens[tokenA] = nil },
		"zero amount":      func(s *rules.TransferSurgeSettings) { s.Tokens[tokenA] = new(big.Int) },
		"amount too large": func(s *rules.TransferSurgeSettings) { s.Tokens[tokenA] = new(big.Int).Lsh(big.NewInt(1), 256) },
		"too many tokens": func(s *rules.TransferSurgeSettings) {
			for i := range rules.MaxSurgeTokens {
				s.Tokens[addr(10_000+i)] = big.NewInt(1)
			}
		},
		"no weight":          func(s *rules.TransferSurgeSettings) { s.Weight = 0 },
		"weight of one":      func(s *rules.TransferSurgeSettings) { s.Weight = anomaly.ScoreScale },
		"no z-score":         func(s *rules.TransferSurgeSettings) { s.MinZScore = 0 },
		"negative spread":    func(s *rules.TransferSurgeSettings) { s.MinSpread = -1 },
		"one sample":         func(s *rules.TransferSurgeSettings) { s.MinSamples = 1 },
		"no history":         func(s *rules.TransferSurgeSettings) { s.History = 0 },
		"history too long":   func(s *rules.TransferSurgeSettings) { s.History = rules.MaxSurgeHistory + 1 },
		"defaults list none": func(s *rules.TransferSurgeSettings) { *s = rules.DefaultTransferSurgeSettings() },
	} {
		s := surgeSettings()
		change(&s)
		_, err := rules.NewTransferSurge(s)
		assert.ErrorIs(t, err, rules.ErrSettings, name)
	}
	s := surgeSettings()
	d, err := rules.NewTransferSurge(s)
	require.NoError(t, err)
	s.Tokens[tokenA].SetInt64(1 << 40)
	delete(s.Tokens, tokenB)
	assert.Equal(t, []uint64{11}, run(t, d, chain(t, none, 0, append(steady(10), 100_000)...)), "settings are copied")
}

func TestTransferSurgeHarness(t *testing.T) {
	// The third token is in the chain from height lateFrom on only, and in every
	// branch from its start: a baseline of it left behind by a rewind would
	// judge the branch before a new detector does.
	const lateFrom = 11
	extend := func(parent anomaly.BlockAnalysisView, branch byte, n int) (out []anomaly.BlockAnalysisView) {
		for i := range n {
			a, b := int64(1000+10*(i%3)), int64(500+i%4)
			if i%5 == 4 && i > 5 { // after the warm-up, which nothing cuts
				a, b = a*1000, b*1000
			}
			logs := append(moving(tokenA, a), moving(tokenB, b)...)
			if branch != 0 || parent.Number()+1 >= lateFrom {
				c := int64(700)
				if branch != 0 && i == 1 {
					c *= 1000 // too early to be judged by a new detector
				}
				logs = append(logs, moving(tokenC, c)...)
			}
			parent = next(t, parent, branch, logs...)
			out = append(out, parent)
		}
		return out
	}
	blocks := extend(none, 0, 20)
	detectors := func() []anomaly.Detector {
		return []anomaly.Detector{surge(t, func(s *rules.TransferSurgeSettings) {
			s.History = 8
			s.Tokens[tokenC] = big.NewInt(100)
		})}
	}
	anomalytest.RequireDeterministic(t, anomalytest.Check{Detectors: detectors, Blocks: blocks})
	anomalytest.RequireRewindable(t, anomalytest.RewindCheck{Detectors: detectors, Blocks: blocks, History: 8,
		Branch: func(k int) []anomaly.BlockAnalysisView {
			parent := none
			if k > 0 {
				parent = blocks[k-1]
			}
			return extend(parent, 1, 15)
		}})
}

// Reading and going back in any mix leaves the state of a detector that only
// read the blocks of the branch it is on.
func FuzzTransferSurgeSequence(f *testing.F) {
	f.Add([]byte{1, 1, 1, 1, 1, 1, 200, 1, 1})
	f.Add([]byte{3, 3, 3, 3, 3, 3, 0x81, 3, 255, 0x8f, 9})
	f.Add([]byte{0, 0, 5, 0x80, 5, 5, 5, 5, 5, 5, 0x82, 250})
	f.Fuzz(func(t *testing.T, in []byte) {
		in = in[:min(len(in), 200)]
		short := func(s *rules.TransferSurgeSettings) { s.History, s.MinSamples = 6, 2 }
		d := surge(t, short)
		var seen []anomaly.BlockAnalysisView // the branch d is on
		branch := byte(0)
		for _, c := range in {
			if c&0x80 != 0 && c < 0x90 { // go back
				back := min(int(c&0x0f), len(seen))
				height := uint64(len(seen) - back)
				err := d.Rewind(height)
				if err != nil {
					require.ErrorIs(t, err, anomaly.ErrHistory)
					continue
				}
				seen, branch = seen[:height], branch+1
				continue
			}
			parent := none
			if len(seen) > 0 {
				parent = seen[len(seen)-1]
			}
			b := next(t, parent, branch, moving(tokenA, int64(c)*int64(c)*int64(c))...)
			seen = append(seen, b)
			got, err := d.AnalyzeBlock(context.Background(), b)
			require.NoError(t, err)
			again, err := d.AnalyzeBlock(context.Background(), b)
			require.NoError(t, err)
			require.Equal(t, got, again)
		}
		fresh := surge(t, short)
		run(t, fresh, seen)
		if slices.ContainsFunc(seen, func(v anomaly.BlockAnalysisView) bool { return len(v.Transactions()[0].Logs) > 0 }) {
			require.NotEmpty(t, fresh.State())
		}
		require.Equal(t, fresh.State(), d.State())
	})
}
