package fetch

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/source"
)

// panicAt panics on the first `times` reads of one height.
type panicAt struct {
	source.Source
	at    uint64
	times int64
	calls atomic.Int64
}

func (s *panicAt) BlockWithReceipts(ctx context.Context, n uint64) (*model.Block, []*model.Receipt, error) {
	if n == s.at && s.calls.Add(1) <= s.times {
		panic("broken answer")
	}
	return s.Source.BlockWithReceipts(ctx, n)
}

// nilReceipt returns a receipt list the size accounting cannot encode.
type nilReceipt struct {
	source.Source
	at uint64
}

func (s nilReceipt) BlockWithReceipts(ctx context.Context, n uint64) (*model.Block, []*model.Receipt, error) {
	b, rs, err := s.Source.BlockWithReceipts(ctx, n)
	if n == s.at {
		rs = []*model.Receipt{nil}
	}
	return b, rs, err
}

// stacks counts the log entries that carry the stack of a panic.
func stacks(logs *observer.ObservedLogs) int {
	n := 0
	for _, e := range logs.All() {
		if _, ok := e.ContextMap()["stack"]; ok {
			n++
		}
	}
	return n
}

// TestPipelinePanicIsAnErrorOfTheBlock: a panic on a goroutine that reads or
// prepares a block ends as an error of that block. Reads are retried; the
// blocks below are indexed and nothing above; the stack is logged once per
// panic.
func TestPipelinePanicIsAnErrorOfTheBlock(t *testing.T) {
	const at, last = 2, 8
	prepare := func(inReads bool) func(*testing.T, *chainHarness) {
		return func(t *testing.T, h *chainHarness) {
			setPreparingFeature(t, h, func(ctx context.Context, b *feature.Block) (feature.PreparedHandler, error) {
				if b.Model.Number != at {
					return feature.PreparedHandler{}, nil
				}
				if inReads {
					return feature.PreparedHandler{}, feature.Deps{}.PrepareReads(ctx, 1, func(context.Context, int) error { panic("broken read") })
				}
				panic("broken preparation")
			})
		}
	}
	cases := map[string]struct {
		setup  func(*testing.T, *chainHarness)
		fails  bool
		stacks int
		queued bool // only with the acquisition queue
	}{
		"one read panics":        {setup: func(_ *testing.T, h *chainHarness) { h.f.SetSource(&panicAt{Source: h.src, at: at, times: 1}) }, stacks: 1},
		"every read panics":      {setup: func(_ *testing.T, h *chainHarness) { h.f.SetSource(&panicAt{Source: h.src, at: at, times: 100}) }, fails: true, stacks: 2},
		"preparation panics":     {setup: prepare(false), fails: true, stacks: 1},
		"prepared read panics":   {setup: prepare(true), fails: true, stacks: 1},
		"size accounting panics": {setup: func(_ *testing.T, h *chainHarness) { h.f.SetSource(nilReceipt{Source: h.src, at: at}) }, fails: true, stacks: 1, queued: true},
	}
	for _, queue := range []bool{false, true} {
		for name, tc := range cases {
			if tc.queued && !queue {
				continue
			}
			if queue {
				name += " with the acquisition queue"
			}
			t.Run(name, func(t *testing.T) {
				h := newChainHarness(t, &Config{NumWorkers: 2, StatePrefetch: true, AcquisitionQueue: queue, MaxRetries: 1}, nil)
				core, logs := observer.New(zap.ErrorLevel)
				h.f.logger = zap.New(core)
				tc.setup(t, h)

				err := h.f.FetchRange(t.Context(), 0, last)
				require.Equal(t, tc.stacks, stacks(logs))
				if !tc.fails {
					require.NoError(t, err)
					h.requireIndexed(t, 0, last)
					return
				}
				require.ErrorContains(t, err, "failed to fetch block 2")
				require.ErrorContains(t, err, "panic: ")
				h.requireIndexed(t, 0, at-1)
				require.Zero(t, h.f.GetPipelineMetrics().InFlight)
			})
		}
	}
}

type panickingRanges struct{ source.Source }

func (panickingRanges) LogsInRange(context.Context, uint64, uint64) ([]*model.Log, error) {
	panic("broken logs")
}

func (panickingRanges) Headers(context.Context, []uint64) (map[uint64]*model.Block, error) {
	return nil, nil
}

// TestSparseReadPanicIsAnError: the range read of the sparse ingest and of
// the declared mode's backfill too.
func TestSparseReadPanicIsAnError(t *testing.T) {
	h := newChainHarness(t, &Config{}, nil)
	core, logs := observer.New(zap.ErrorLevel)
	h.f.logger = zap.New(core)
	h.f.SetSparse(true)
	h.f.SetSource(panickingRanges{h.src})
	err := h.f.FetchRange(t.Context(), 0, 5)
	require.ErrorContains(t, err, "read blocks 0..5: panic: broken logs")
	require.Equal(t, 1, stacks(logs))

	err = h.f.backfillFromNode(t.Context(), nil, 0, 5, nil, nil)
	require.ErrorContains(t, err, "read blocks 0..5: panic: broken logs")
	require.Equal(t, 2, stacks(logs))
}
