package anomalytest

import (
	"cmp"
	"context"
	"errors"
	"math/big"
	"math/rand/v2"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

// probe reports one finding per block whose rule key rule computes.
type probe struct {
	id   string // "probe" when empty
	rule func(context.Context, anomaly.BlockAnalysisView) (string, error)
}

func (p probe) ID() string               { return cmp.Or(p.id, "probe") }
func (probe) Version() string            { return "1" }
func (probe) Category() anomaly.Category { return anomaly.CategoryNetworkDoS }
func (p probe) AnalyzeBlock(ctx context.Context, v anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	rule, err := p.rule(ctx, v)
	if err != nil {
		return nil, err
	}
	f, err := anomaly.NewFinding(anomaly.FindingParams{DetectorID: p.ID(), DetectorVersion: p.Version(),
		Category: p.Category(), Severity: anomaly.SeverityInfo, ChainID: v.ChainID(),
		BlockNumber: new(v.Number()), BlockHash: v.Hash(), RuleKey: rule})
	if err != nil {
		return nil, err
	}
	return []anomaly.Finding{f}, nil
}

func check(t *testing.T, rule func() func(context.Context, anomaly.BlockAnalysisView) (string, error)) Check {
	t.Helper()
	var blocks []anomaly.BlockAnalysisView
	for n := range uint64(3) {
		v, err := anomaly.NewBlockAnalysisView(anomaly.BlockInput{ChainID: 1,
			Block: &model.Block{Number: n, Hash: common.BigToHash(new(big.Int).SetUint64(n + 1))}})
		require.NoError(t, err)
		blocks = append(blocks, v)
	}
	return Check{Blocks: blocks, Detectors: func() []anomaly.Detector {
		return []anomaly.Detector{probe{rule: rule()}}
	}}
}

// mapOrder takes the first key of a map range.
func mapOrder() func(context.Context, anomaly.BlockAnalysisView) (string, error) {
	m := map[int]bool{}
	for i := range 64 {
		m[i] = true
	}
	return func(context.Context, anomaly.BlockAnalysisView) (string, error) {
		for k := range m {
			return strconv.Itoa(k), nil
		}
		return "", nil
	}
}

// goroutineTiming takes whichever of two goroutines answers first.
func goroutineTiming() func(context.Context, anomaly.BlockAnalysisView) (string, error) {
	return func(context.Context, anomaly.BlockAnalysisView) (string, error) {
		first := make(chan string, 2)
		for _, name := range []string{"left", "right"} {
			d := rand.N(200 * time.Microsecond)
			go func() {
				time.Sleep(d)
				first <- name
			}()
		}
		winner := <-first
		<-first
		return winner, nil
	}
}

var shared atomic.Int64

// sharedState keeps state outside the detector instance.
func sharedState() func(context.Context, anomaly.BlockAnalysisView) (string, error) {
	return func(context.Context, anomaly.BlockAnalysisView) (string, error) {
		return strconv.FormatInt(shared.Add(1), 10), nil
	}
}

// ownState numbers the blocks this instance has seen, by hash, so that a
// block shown again keeps its number.
func ownState() func(context.Context, anomaly.BlockAnalysisView) (string, error) {
	seen := map[common.Hash]int{}
	return func(_ context.Context, v anomaly.BlockAnalysisView) (string, error) {
		if _, ok := seen[v.Hash()]; !ok {
			seen[v.Hash()] = len(seen) + 1
		}
		return strconv.Itoa(seen[v.Hash()]), nil
	}
}

// callCount counts calls, so a block shown again is counted again.
func callCount() func(context.Context, anomaly.BlockAnalysisView) (string, error) {
	calls := 0
	return func(context.Context, anomaly.BlockAnalysisView) (string, error) {
		calls++
		return strconv.Itoa(calls), nil
	}
}

func TestCompare(t *testing.T) {
	tests := []struct {
		name string
		rule func() func(context.Context, anomaly.BlockAnalysisView) (string, error)
		ok   bool
	}{
		{"instance state", ownState, true},
		{"counts calls", callCount, false},
		{"map order", mapOrder, false},
		{"goroutine timing", goroutineTiming, false},
		{"shared state", sharedState, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := compare(context.Background(), check(t, tt.rule))
			if tt.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, errDiffers)
		})
	}
}

func TestCompareRefusals(t *testing.T) {
	boom := errors.New("boom")
	failing := func() func(context.Context, anomaly.BlockAnalysisView) (string, error) {
		return func(context.Context, anomaly.BlockAnalysisView) (string, error) { return "", boom }
	}
	assert.ErrorIs(t, compare(context.Background(), check(t, failing)), boom)

	noBlocks := check(t, ownState)
	noBlocks.Blocks = nil
	assert.ErrorContains(t, compare(context.Background(), noBlocks), "no findings")

	duplicate := check(t, ownState)
	duplicate.Detectors = func() []anomaly.Detector { return []anomaly.Detector{probe{}, probe{}} }
	assert.ErrorIs(t, compare(context.Background(), duplicate), anomaly.ErrDuplicateDetector)

	assert.ErrorContains(t, compare(context.Background(), Check{}), "Detectors")
}

// One detector with findings does not prove anything about a silent one.
func TestCompareNeedsFindingsOfEveryDetector(t *testing.T) {
	c := check(t, ownState)
	c.Detectors = func() []anomaly.Detector {
		return []anomaly.Detector{probe{rule: ownState()}, silent{probe{id: "quiet"}}}
	}
	assert.ErrorContains(t, compare(context.Background(), c), "quiet")
}

type silent struct{ probe }

func (silent) AnalyzeBlock(context.Context, anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	return nil, nil
}

func TestRequireDeterministic(t *testing.T) {
	RequireDeterministic(t, check(t, ownState))
}
