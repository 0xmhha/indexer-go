package anomaly

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/internal/recovered"
)

// Detector judges blocks.
//
// A detector may keep state between blocks, such as a rolling baseline or
// approvals seen earlier, under these rules. The state is a function of the
// blocks it was shown, in order: the same blocks give the same state.
// AnalyzeBlock may be called again for a block, after it or a detector run
// later failed, and must then count the block once and give the same answer.
//
// A reorganization removes blocks, and state built from them has to be undone.
// The interface has no rollback call yet. It is added together with the first
// detector that keeps state over blocks; until then a detector must not keep
// such state in production.
type Detector interface {
	// ID names the detector. Its findings carry it.
	ID() string
	// Version changes when the detector judges differently.
	Version() string
	// Category is the category of its findings.
	Category() Category
	// AnalyzeBlock judges one block, in ascending height order. Its findings
	// carry the detector's ID, Version and Category and name the viewed block.
	AnalyzeBlock(ctx context.Context, view BlockAnalysisView) ([]Finding, error)
}

// Errors of NewRegistry and Registry.Analyze.
var (
	ErrDuplicateDetector = errors.New("duplicate detector id")
	ErrDuplicateFinding  = errors.New("duplicate finding")
	ErrForeignFinding    = errors.New("finding of another detector or block")
)

type registered struct {
	id, version string
	category    Category
	detector    Detector
}

// Registry runs a fixed set of detectors. It is not safe for concurrent use,
// since detectors keep state between blocks.
type Registry struct {
	detectors []registered // sorted by id
}

// NewRegistry makes a registry of the detectors, whose ids differ. Ids and
// versions are UTF-8 without NUL bytes.
func NewRegistry(detectors ...Detector) (*Registry, error) {
	r := &Registry{}
	for _, d := range detectors {
		if v := reflect.ValueOf(d); d == nil || v.Kind() == reflect.Pointer && v.IsNil() {
			return nil, ErrMissingDetector
		}
		e := registered{detector: d}
		if err := recovered.Call(func() error {
			e.id, e.version, e.category = d.ID(), d.Version(), d.Category()
			return nil
		}); err != nil {
			return nil, fmt.Errorf("detector %T: %w", d, err)
		}
		if e.id == "" || e.version == "" {
			return nil, fmt.Errorf("%w: %T", ErrMissingDetector, d)
		}
		if !validText(e.id, e.version) {
			return nil, fmt.Errorf("%w: detector %T", ErrInvalidText, d)
		}
		if !e.category.valid() {
			return nil, fmt.Errorf("%w: detector %s: category %q", ErrUnknownValue, e.id, e.category)
		}
		r.detectors = append(r.detectors, e)
	}
	slices.SortFunc(r.detectors, func(a, b registered) int { return cmp.Compare(a.id, b.id) })
	for i := 1; i < len(r.detectors); i++ {
		if r.detectors[i].id == r.detectors[i-1].id {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateDetector, r.detectors[i].id)
		}
	}
	return r, nil
}

// Analyze runs every detector over the block, one at a time in id order, and
// returns their findings sorted by detector id and finding ID. It returns no
// findings when any detector fails or ctx ends. A panic of a detector is its
// error, a *recovered.PanicError with the stack; a panic on a goroutine that a
// detector started is not covered.
func (r *Registry) Analyze(ctx context.Context, view BlockAnalysisView) ([]Finding, error) {
	if view.hash == (common.Hash{}) {
		return nil, fmt.Errorf("%w: view not made by NewBlockAnalysisView", ErrMissingBlockHash)
	}
	var all []Finding
	for _, d := range r.detectors {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var found []Finding
		err := recovered.Call(func() (err error) {
			found, err = d.analyze(ctx, view)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("detector %s, block %d: %w", d.id, view.number, err)
		}
		all = append(all, found...)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return all, nil
}

// analyze returns the detector's findings, checked and sorted by ID.
func (d registered) analyze(ctx context.Context, view BlockAnalysisView) ([]Finding, error) {
	found, err := d.detector.AnalyzeBlock(ctx, view)
	if err != nil {
		return nil, err
	}
	found = slices.Clone(found)
	for _, f := range found {
		if f.p.DetectorID != d.id || f.p.DetectorVersion != d.version || f.p.Category != d.category ||
			f.p.ChainID != view.chainID || f.p.BlockNumber != view.number || f.p.BlockHash != view.hash {
			return nil, ErrForeignFinding
		}
	}
	slices.SortFunc(found, func(a, b Finding) int { return bytes.Compare(a.id[:], b.id[:]) })
	for i := 1; i < len(found); i++ {
		if found[i].id == found[i-1].id {
			return nil, fmt.Errorf("%w: %s", ErrDuplicateFinding, found[i].id)
		}
	}
	return found, nil
}
