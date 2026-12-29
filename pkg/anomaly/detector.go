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
// approvals seen earlier. It then has to be a Rewinder, so that a
// reorganization can take back what it learned from removed blocks. The state
// is a function of the blocks it was shown, in order: the same blocks give the
// same state. AnalyzeBlock may be called again for a block, after it or a
// detector run later failed, and must then count the block once and give the
// same answer.
//
// A detector is used by one goroutine at a time.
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

// Rewinder is a Detector that keeps state over blocks and can take it back.
// Whoever runs it keeps to this order of calls:
//
//   - The first block may be of any height. A new instance knows nothing, so
//     what it finds depends on where it started. To judge a chain from a
//     height as an instance that ran before did, start at the same block.
//   - Each further AnalyzeBlock is for the next height, and the block names
//     the last one as its parent. No height is skipped, also when the block
//     has nothing for the detector.
//   - The last block may be given again. It counts once and gets the same
//     answer.
//   - Anything else, a gap, an older block or a block of another branch, is
//     refused with ErrBlockOrder and changes nothing.
//   - After a reorganization, Rewind to the fork block comes first, then the
//     blocks of the new branch in order.
//
// A call that returns an error leaves the blocks read before it as they were,
// except that a failed AnalyzeBlock of the last block may have taken that
// block back. Giving the block again is right in both cases. When that was the
// only block it had read, the detector may be left as new, and then takes any
// block.
type Rewinder interface {
	Detector
	// Rewind forgets every block above height. The state that judges later
	// blocks is then that of a detector that never read them. A height at or
	// above the last block forgets nothing. Until it has read more blocks, it
	// may then be able to go less far back than that detector.
	//
	// A detector keeps a bounded history. When height is older than that,
	// Rewind returns ErrHistory and changes nothing: the caller then makes a
	// new instance and reads earlier blocks again.
	//
	// The block at height itself may not be repeatable afterwards: give the
	// one above it.
	Rewind(height uint64) error
}

// Errors of a Rewinder.
var (
	ErrBlockOrder = errors.New("block out of order")
	ErrHistory    = errors.New("height is older than the detector's history")
)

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

// Rewind tells every Rewinder of the registry to forget the blocks above
// height, in id order. The other detectors keep nothing. After an error some
// detectors have gone back and others have not: the caller discards the
// registry and makes one with new detectors. A panic of a detector is its
// error, as in Analyze.
func (r *Registry) Rewind(height uint64) error {
	var errs []error
	for _, d := range r.detectors {
		rw, ok := d.detector.(Rewinder)
		if !ok {
			continue
		}
		if err := recovered.Call(func() error { return rw.Rewind(height) }); err != nil {
			errs = append(errs, fmt.Errorf("detector %s: %w", d.id, err))
		}
	}
	return errors.Join(errs...)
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
