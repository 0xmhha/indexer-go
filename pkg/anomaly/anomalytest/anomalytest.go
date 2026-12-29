// Package anomalytest checks that anomaly detectors are deterministic: the
// same blocks give the same findings, byte for byte. RequireRewindable also
// checks that a detector with state can take blocks back.
package anomalytest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// Check is what RequireDeterministic analyzes and compares.
type Check struct {
	// Detectors makes new instances of the detectors checked. Each run has
	// its own, so what they keep between blocks starts empty.
	Detectors func() []anomaly.Detector
	// Blocks are analyzed in order. Every detector must report at least one
	// finding about them.
	Blocks []anomaly.BlockAnalysisView
}

// replicas are the numbers of runs made side by side after the first one.
var replicas = []int{8, 32}

var errDiffers = errors.New("not deterministic")

// RequireDeterministic analyzes c.Blocks once and requires the same findings
// from later runs:
//
//   - a run that analyzes each block twice in a row, as after a failed
//     attempt: a detector that counts the repeated block again differs;
//   - 8 and then 32 runs side by side: a detector that depends on a map's
//     order or on state outside its instance differs.
//
// It does not check reorganizations; RequireRewindable does. c.Blocks of a
// detector with state are a chain.
//
// Passing is evidence, not proof. Go picks a map's order at random in each
// run, so an order that rarely varies, such as that of a map with two keys,
// may not show up. Dependence on the order in which goroutines answer is
// usually missed without -race, so run tests of detectors with it.
func RequireDeterministic(t testing.TB, c Check) {
	t.Helper()
	if err := compare(context.Background(), c); err != nil {
		t.Fatalf("anomalytest: %v", err)
	}
}

func compare(ctx context.Context, c Check) error {
	if c.Detectors == nil {
		return errors.New("Check.Detectors is nil")
	}
	detectors := c.Detectors()
	r, err := anomaly.NewRegistry(detectors...)
	if err != nil {
		return err
	}
	want, reported, err := analyze(ctx, r, c.Blocks, 1)
	if err != nil {
		return err
	}
	if len(detectors) == 0 {
		return errors.New("no detectors to check")
	}
	for _, d := range detectors {
		if !reported[d.ID()] {
			return fmt.Errorf("detector %s gave no findings; the check would prove nothing about it", d.ID())
		}
	}
	if err := compareRetried(ctx, c, want); err != nil {
		return err
	}
	for _, n := range replicas {
		if err := compareSideBySide(ctx, c, n, want); err != nil {
			return err
		}
	}
	return nil
}

// compareRetried analyzes each block twice in a row and compares both answers
// with want, which also shows that repeating a block leaves later ones alone.
func compareRetried(ctx context.Context, c Check, want [][]byte) error {
	r, err := anomaly.NewRegistry(c.Detectors()...)
	if err != nil {
		return err
	}
	_, _, err = analyze(ctx, r, c.Blocks, 2, want...)
	return err
}

// compareSideBySide analyzes the blocks in n goroutines at once and compares
// each result with want.
func compareSideBySide(ctx context.Context, c Check, n int, want [][]byte) error {
	registries := make([]*anomaly.Registry, n)
	for i := range registries {
		r, err := anomaly.NewRegistry(c.Detectors()...)
		if err != nil {
			return err
		}
		registries[i] = r
	}
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i, r := range registries {
		wg.Go(func() {
			_, _, errs[i] = analyze(ctx, r, c.Blocks, 1, want...)
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// analyze analyzes each block the given number of times in a row. It returns
// each block's first findings as JSON and the ids of the detectors that
// reported any. Every answer must equal want's for the block, or without want
// the block's first one.
func analyze(ctx context.Context, r *anomaly.Registry, blocks []anomaly.BlockAnalysisView, times int,
	want ...[]byte) ([][]byte, map[string]bool, error) {
	out, reported := make([][]byte, len(blocks)), map[string]bool{}
	for i, b := range blocks {
		for attempt := range times {
			findings, err := r.Analyze(ctx, b)
			if err != nil {
				return nil, nil, err
			}
			for _, f := range findings {
				reported[f.DetectorID()] = true
			}
			got, err := json.Marshal(findings)
			if err != nil {
				return nil, nil, fmt.Errorf("encoding findings: %w", err)
			}
			if attempt == 0 {
				out[i] = got
			}
			first := out[i]
			if want != nil {
				first = want[i]
			}
			if !bytes.Equal(first, got) {
				return nil, nil, fmt.Errorf("%w: block %d, attempt %d, gave\n  first: %s\n  again: %s",
					errDiffers, b.Number(), attempt+1, first, got)
			}
		}
	}
	return out, reported, nil
}
