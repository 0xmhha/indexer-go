package anomalytest

import (
	"context"
	"math/big"
	"slices"
	"strconv"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

type read struct {
	number uint64
	hash   common.Hash
}

// counter keeps the blocks it read and reports how many there are and the
// first one. With its other fields zero it rewinds correctly; each of them
// breaks one thing.
type counter struct {
	probe
	history int
	seen    []read
	rewinds int // calls of Rewind that had blocks to forget

	forgetNothing   bool // Rewind keeps every block
	forgetAll       bool // Rewind keeps the number of blocks but not which
	forgetAbove     bool // a Rewind above the last block forgets everything
	forgetOnce      bool // only the first Rewind forgets
	refuseSecond    bool // the second Rewind is refused as too old
	quietOnBranches bool // no finding about a block of another branch
}

func newCounter(change ...func(*counter)) *counter {
	c := &counter{history: 4}
	for _, f := range change {
		f(c)
	}
	c.rule = func(_ context.Context, v anomaly.BlockAnalysisView) (string, error) {
		if len(c.seen) == 0 || c.seen[len(c.seen)-1].hash != v.Hash() {
			c.seen = append(c.seen, read{v.Number(), v.Hash()})
		}
		return strconv.Itoa(len(c.seen)) + c.seen[0].hash.Hex(), nil
	}
	return c
}

func (c *counter) AnalyzeBlock(ctx context.Context, v anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	found, err := c.probe.AnalyzeBlock(ctx, v)
	if c.quietOnBranches && v.Hash()[common.HashLength-1] != 0 {
		return nil, err
	}
	return found, err
}

func (c *counter) Rewind(height uint64) error {
	keep := slices.IndexFunc(c.seen, func(r read) bool { return r.number > height })
	if keep < 0 {
		if c.forgetAbove {
			c.seen = nil
		}
		return nil
	}
	c.rewinds++
	switch {
	case len(c.seen)-keep > c.history, c.refuseSecond && c.rewinds == 2:
		return anomaly.ErrHistory
	case c.forgetNothing, c.forgetOnce && c.rewinds > 1:
	case c.forgetAll:
		c.seen = slices.Repeat([]read{{}}, keep)
	default:
		c.seen = c.seen[:keep]
	}
	return nil
}

// rewindCheck has a chain of 8 blocks from the height start, and branches of
// the given length.
func rewindCheck(t *testing.T, start, branch uint64, change ...func(*counter)) RewindCheck {
	t.Helper()
	chainOf := func(parent common.Hash, from, count, id uint64) (out []anomaly.BlockAnalysisView) {
		for n := from; n < from+count; n++ {
			hash := common.BigToHash(new(big.Int).SetUint64((n+1)<<8 | id))
			v, err := anomaly.NewBlockAnalysisView(anomaly.BlockInput{ChainID: 1,
				Block: &model.Block{Number: n, Hash: hash, ParentHash: parent}})
			require.NoError(t, err)
			out, parent = append(out, v), hash
		}
		return out
	}
	blocks := chainOf(common.Hash{}, start, 8, 0)
	return RewindCheck{Blocks: blocks, History: 4,
		Detectors: func() []anomaly.Detector { return []anomaly.Detector{newCounter(change...)} },
		Branch: func(k int) []anomaly.BlockAnalysisView {
			parent := common.Hash{}
			if k > 0 {
				parent = blocks[k-1].Hash()
			}
			return chainOf(parent, start+uint64(k), branch, 1)
		}}
}

func TestCompareRewind(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]RewindCheck{
		"a chain from height 1": rewindCheck(t, 1, 3),
		// There is no height below block 0.
		"a chain from height 0": rewindCheck(t, 0, 3),
		// Going back from a long branch may be refused.
		"branches longer than the history": rewindCheck(t, 1, 6),
	} {
		require.NoError(t, compareRewound(ctx, c), name)
	}
	RequireRewindable(t, rewindCheck(t, 1, 3))

	for name, broken := range map[string]func(*counter){
		"forgets nothing":                 func(c *counter) { c.forgetNothing = true },
		"forgets everything":              func(c *counter) { c.forgetAll = true },
		"history too short":               func(c *counter) { c.history = 3 },
		"forgets when told a high height": func(c *counter) { c.forgetAbove = true },
		"goes back only once":             func(c *counter) { c.forgetOnce = true },
		"refuses within its history":      func(c *counter) { c.refuseSecond = true },
	} {
		assert.Error(t, compareRewound(ctx, rewindCheck(t, 1, 3, broken)), name)
	}
	quiet := rewindCheck(t, 1, 3, func(c *counter) { c.quietOnBranches = true })
	assert.ErrorContains(t, compareRewound(ctx, quiet), "no findings about the branches")

	stateless := rewindCheck(t, 1, 3)
	stateless.Detectors = func() []anomaly.Detector { return []anomaly.Detector{probe{rule: ownState()}} }
	assert.ErrorContains(t, compareRewound(ctx, stateless), "no detector")
	assert.Error(t, compareRewound(ctx, RewindCheck{}))
}
