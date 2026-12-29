package rules_test

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// noise makes the amount of one block from seeded, synthetic data. Floats only
// make samples here; the detector sees integers.
type noise struct {
	name   string
	amount func(rng *rand.Rand, block int) float64
}

const (
	usualAmount = 1_000_000
	day         = 7200 // blocks of 12 seconds
)

var noises = []noise{
	{"uniform 0.5 to 1.5", func(r *rand.Rand, _ int) float64 { return 0.5 + r.Float64() }},
	{"about normal, sd 0.2", func(r *rand.Rand, _ int) float64 { return max(0.01, 1+0.2*r.NormFloat64()) }},
	{"log-normal, sigma 1", func(r *rand.Rand, _ int) float64 { return math.Exp(r.NormFloat64()) }},
	{"log-normal, sigma 2", func(r *rand.Rand, _ int) float64 { return math.Exp(2 * r.NormFloat64()) }},
	{"daily rhythm", func(r *rand.Rand, block int) float64 {
		wave := math.Abs(float64(block%day)/day*2 - 1) // 1 to 0 to 1
		return (0.2 + 1.6*wave) * (0.7 + 0.6*r.Float64())
	}},
}

// TestSurgeMeasure prints how TransferSurge behaves for several values of
// LearnZScore, with otherwise default settings. It gates nothing and takes
// about a minute:
//
//	ANOMALY_SURGE_MEASURE=1 go test -run TestSurgeMeasure -v ./pkg/anomaly/rules
func TestSurgeMeasure(t *testing.T) {
	if os.Getenv("ANOMALY_SURGE_MEASURE") == "" {
		t.Skip("set ANOMALY_SURGE_MEASURE=1 to measure")
	}
	const blocks, seeds = 10_000, 5
	var out strings.Builder
	for _, k := range []anomaly.Score{1_000_000, 1_500_000, 2_000_000, 3_000_000, 6_000_000} {
		fmt.Fprintf(&out, "\nk=%s\n", k)
		for _, n := range noises {
			total := 0
			for seed := range uint64(seeds) {
				total += findingsOn(t, k, n, seed, blocks)
			}
			fmt.Fprintf(&out, "  findings per %d blocks, %s: %d.%d\n", blocks, n.name, total/seeds, total*10/seeds%10)
		}
		for _, factor := range []int64{3, 10} {
			count, last := learning(t, k, factor)
			fmt.Fprintf(&out, "  lasting level of %dx: %d findings, the last at block %d of the level\n", factor, count, last)
		}
		silent := silentAmounts(t, k, 50)
		fmt.Fprintf(&out, "  largest silent amount of block 1, 10, 25, 40, 50: %d, %d, %d, %d, %d\n",
			silent[0], silent[9], silent[24], silent[39], silent[49])
		fmt.Fprintf(&out, "  blocks of 1 unit after which a move of 2000 is silent: %s\n", dustNeeded(t, k, 200))
	}
	t.Log(out.String())
}

func findingsOn(t *testing.T, k anomaly.Score, n noise, seed uint64, blocks int) (found int) {
	d := defaultSurge(t)
	d.SetLearnZScore(k)
	rng := rand.New(rand.NewPCG(seed, 7))
	var last anomaly.BlockAnalysisView
	const warm = 30
	for i := range warm + blocks {
		last = next(t, last, 0, moving(tokenA, int64(usualAmount*n.amount(rng, i))+1)...)
		got, err := d.AnalyzeBlock(context.Background(), last)
		require.NoError(t, err)
		if i >= warm {
			found += len(got)
		}
	}
	return found
}

// learning counts the findings while amounts stay at factor times the usual.
func learning(t *testing.T, k anomaly.Score, factor int64) (count, last int) {
	d := defaultSurge(t)
	d.SetLearnZScore(k)
	amounts := steady(40)
	for _, a := range steady(2000) {
		amounts = append(amounts, a*factor)
	}
	for _, height := range run(t, d, chain(t, none, 0, amounts...)) {
		count, last = count+1, int(height)-40
	}
	return count, last
}

// silentAmounts is what each block can move at most without a finding when
// every block before it moved as much as it could.
func silentAmounts(t *testing.T, k anomaly.Score, n int) (out []int64) {
	d := defaultSurge(t)
	d.SetLearnZScore(k)
	blocks := chain(t, none, 0, steady(40)...)
	run(t, d, blocks)
	last := blocks[len(blocks)-1]
	for range n {
		amount := d.LargestSilent(tokenA).Int64()
		out = append(out, amount)
		last = next(t, last, 0, moving(tokenA, amount)...)
		require.Empty(t, run(t, d, []anomaly.BlockAnalysisView{last}))
	}
	return out
}

// dustNeeded is the smallest number of blocks moving 1 unit after which twice
// the usual amount is no longer reported.
func dustNeeded(t *testing.T, k anomaly.Score, most int) string {
	d := defaultSurge(t)
	d.SetLearnZScore(k)
	blocks := chain(t, none, 0, steady(40)...)
	run(t, d, blocks)
	last := blocks[len(blocks)-1]
	for dust := 1; dust <= most; dust++ {
		last = next(t, last, 0, moving(tokenA, 1)...)
		require.Empty(t, run(t, d, []anomaly.BlockAnalysisView{last}))
		if d.LargestSilent(tokenA).Int64() >= 2000 {
			return fmt.Sprint(dust)
		}
	}
	return fmt.Sprintf("more than %d", most)
}
