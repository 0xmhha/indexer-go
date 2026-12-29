package anomalytest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// RewindCheck is what RequireRewindable reads and compares.
type RewindCheck struct {
	// Detectors makes new instances of the detectors checked. At least one is
	// an anomaly.Rewinder.
	Detectors func() []anomaly.Detector
	// Blocks are a chain: consecutive heights, each naming the one before as
	// its parent.
	Blocks []anomaly.BlockAnalysisView
	// Branch returns the blocks of another branch, which follow Blocks[:fork].
	// Every Rewinder reports a finding about at least one of them.
	Branch func(fork int) []anomaly.BlockAnalysisView
	// History is the number of blocks every Rewinder has to be able to take
	// back.
	History int
}

// RequireRewindable goes back to every height of c.Blocks and continues on
// another branch. The findings about that branch have to be those of detectors
// that only saw it, and after going back once more, the findings about the
// rest of c.Blocks those of the first time. A refusal with anomaly.ErrHistory
// is accepted only beyond c.History.
//
// It compares findings, so state that changes no finding of these blocks goes
// unnoticed: choose blocks whose findings depend on the blocks before them.
func RequireRewindable(t testing.TB, c RewindCheck) {
	t.Helper()
	if err := compareRewound(context.Background(), c); err != nil {
		t.Fatalf("anomalytest: %v", err)
	}
}

func compareRewound(ctx context.Context, c RewindCheck) error {
	if c.Detectors == nil || c.Branch == nil || len(c.Blocks) == 0 || c.History < 1 {
		return errors.New("RewindCheck needs Detectors, Blocks, Branch and History")
	}
	var rewinders []string
	for _, d := range c.Detectors() {
		if _, ok := d.(anomaly.Rewinder); ok {
			rewinders = append(rewinders, d.ID())
		}
	}
	if len(rewinders) == 0 {
		return errors.New("no detector is a Rewinder")
	}
	r, err := anomaly.NewRegistry(c.Detectors()...)
	if err != nil {
		return err
	}
	want, _, err := analyze(ctx, r, c.Blocks, 1)
	if err != nil {
		return err
	}
	// Going back to a height above the last block forgets nothing.
	last := len(c.Blocks) - 1
	if err := r.Rewind(c.Blocks[last].Number() + 1); err != nil {
		return err
	}
	if _, _, err := analyze(ctx, r, c.Blocks[last:], 1, want[last:]...); err != nil {
		return err
	}

	reported := map[string]bool{}
	first := 0
	if c.Blocks[0].Number() == 0 {
		first = 1 // there is no height below block 0
	}
	for fork := first; fork < len(c.Blocks); fork++ {
		height := c.Blocks[0].Number() + uint64(fork) - 1
		if err := compareFork(ctx, c, fork, height, want, reported); err != nil {
			return fmt.Errorf("back to height %d: %w", height, err)
		}
	}
	if i := slices.IndexFunc(rewinders, func(id string) bool { return !reported[id] }); i >= 0 {
		return fmt.Errorf("detector %s gave no findings about the branches", rewinders[i])
	}
	return nil
}

func compareFork(ctx context.Context, c RewindCheck, fork int, height uint64, want [][]byte, reported map[string]bool) error {
	r, err := anomaly.NewRegistry(c.Detectors()...)
	if err != nil {
		return err
	}
	if _, _, err := analyze(ctx, r, c.Blocks, 1, want...); err != nil {
		return err
	}
	if err := r.Rewind(height); err != nil {
		if errors.Is(err, anomaly.ErrHistory) && len(c.Blocks)-fork > c.History {
			return nil
		}
		return err
	}
	fresh, err := anomaly.NewRegistry(c.Detectors()...)
	if err != nil {
		return err
	}
	branch := c.Branch(fork)
	if _, _, err := analyze(ctx, fresh, c.Blocks[:fork], 1); err != nil {
		return err
	}
	// Only what is found about the branch itself counts as reported.
	onlyBranch, found, err := analyze(ctx, fresh, branch, 1)
	if err != nil {
		return err
	}
	for id := range found {
		reported[id] = true
	}
	if _, _, err := analyze(ctx, r, branch, 1, onlyBranch...); err != nil {
		return err
	}
	if err := r.Rewind(height); err != nil {
		if errors.Is(err, anomaly.ErrHistory) && len(branch) > c.History {
			return nil
		}
		return err
	}
	_, _, err = analyze(ctx, r, c.Blocks[fork:], 1, want[fork:]...)
	return err
}
