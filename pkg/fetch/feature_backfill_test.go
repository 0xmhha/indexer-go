package fetch

import (
	"context"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/source"
	storagepkg "github.com/0xmhha/indexer-go/pkg/storage"
)

// The online backfill tests run on a Pebble database with made-up blocks, so
// a reorganization can be put at an exact point of a backfill step.

const countingFeatureName = "test.handled_counter"

// handled counts the times each block is handled, and runs onHandle first.
var handled struct {
	sync.Mutex
	blocks   map[common.Hash]int
	onHandle func()
}

type countingFeature struct{}

func init() { feature.Register(countingFeature{}) }

func (countingFeature) Name() string           { return countingFeatureName }
func (countingFeature) Requires() []string     { return nil }
func (countingFeature) OrderIndependent() bool { return true }
func (countingFeature) Register(r feature.Registrar) error {
	r.OnBlock(feature.BlockHandlerFunc(func(_ context.Context, b *feature.Block) error {
		handled.Lock()
		defer handled.Unlock()
		if handled.onHandle != nil {
			handled.onHandle()
		}
		handled.blocks[b.Model.Hash]++
		return nil
	}))
	return nil
}

func handledTimes(h common.Hash) int {
	handled.Lock()
	defer handled.Unlock()
	return handled.blocks[h]
}

// hookedStore runs onRead once, after the block at readAt has been read and
// before the caller sees it.
type hookedStore struct {
	*storagepkg.PebbleStorage
	readAt uint64
	onRead func()
}

func (s *hookedStore) GetBlock(ctx context.Context, n uint64) (*model.Block, error) {
	b, err := s.PebbleStorage.GetBlock(ctx, n)
	if s.onRead != nil && n == s.readAt {
		run := s.onRead
		s.onRead = nil
		run()
	}
	return b, err
}

type backfillHarness struct {
	f     *Fetcher
	store *hookedStore
	p     *feature.Pipeline
}

func testBlock(n uint64, branch byte, parent common.Hash) *model.Block {
	return &model.Block{Number: n, Time: 100 + n, ParentHash: parent,
		Hash: common.BigToHash(new(big.Int).SetUint64(uint64(branch)<<32 | n))}
}

// newBackfillHarness stores blocks 0..head without the counting feature.
func newBackfillHarness(t *testing.T, head uint64) *backfillHarness {
	t.Helper()
	db, err := storagepkg.NewPebbleStorage(storagepkg.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store := &hookedStore{PebbleStorage: db}
	f := NewFetcher(nil, store, &Config{RetryDelay: time.Millisecond}, zap.NewNop(), nil)
	t.Cleanup(f.Close)
	handled.Lock()
	handled.blocks, handled.onHandle = map[common.Hash]int{}, nil
	handled.Unlock()
	h := &backfillHarness{f: f, store: store}
	h.index(t, 0, head, 1)
	h.p, err = feature.Build([]string{countingFeatureName}, feature.Deps{Storage: db})
	require.NoError(t, err)
	return h
}

// index stores blocks from..to of a branch on top of block from-1.
func (h *backfillHarness) index(t *testing.T, from, to uint64, branch byte) {
	t.Helper()
	var parent common.Hash
	if from > 0 {
		b, err := h.store.PebbleStorage.GetBlock(context.Background(), from-1)
		require.NoError(t, err)
		parent = b.Hash
	}
	for n := from; n <= to; n++ {
		b := testBlock(n, branch, parent)
		require.NoError(t, h.f.indexBlock(context.Background(), fetchedFromModel(b, nil)))
		parent = b.Hash
	}
}

func (h *backfillHarness) setGap(t *testing.T, from, to uint64) {
	t.Helper()
	require.NoError(t, h.store.SetFeatureState(context.Background(), countingFeatureName,
		port.FeatureState{Active: true, Gap: &port.BlockRange{From: from, To: to}}))
}

func (h *backfillHarness) gap(t *testing.T) *port.BlockRange {
	t.Helper()
	states, err := h.store.FeatureStates(context.Background())
	require.NoError(t, err)
	return states[countingFeatureName].Gap
}

func (h *backfillHarness) step() (bool, error) {
	return h.f.onlineBackfillStep(context.Background(), h.p, h.store, countingFeatureName, 0)
}

// drain runs steps until the gap is filled.
func (h *backfillHarness) drain(t *testing.T) {
	t.Helper()
	for i := 0; i < 100; i++ {
		done, err := h.step()
		require.NoError(t, err)
		if done {
			return
		}
	}
	t.Fatal("the gap is never filled")
}

// TestBackfillStepAcrossRollback rolls blocks back after a step has read its
// block and before the writer takes it: a block no longer in the gap is not
// handled, and the new blocks are handled once, by ingest.
func TestBackfillStepAcrossRollback(t *testing.T) {
	const head = uint64(9)
	for _, tc := range []struct {
		name string
		fork uint64
		gap  *port.BlockRange // left by the rollback
		read error            // of the interrupted step
	}{
		{name: "gap shortened", fork: 5, gap: &port.BlockRange{From: 3, To: 5}},
		{name: "gap removed", fork: 2, read: errOutsideGap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBackfillHarness(t, head)
			h.setGap(t, 3, 8)
			old := make([]*model.Block, head+1)
			for n := range old {
				b, err := h.store.PebbleStorage.GetBlock(context.Background(), uint64(n))
				require.NoError(t, err)
				old[n] = b
			}
			h.store.readAt = 3
			h.store.onRead = func() {
				require.NoError(t, h.f.rollbackTo(context.Background(), h.store, tc.fork))
				require.Equal(t, tc.gap, h.gap(t))
				h.f.SetFeatures(h.p)
				h.index(t, tc.fork+1, head, 2)
			}

			_, err := h.step()
			require.ErrorIs(t, err, tc.read)
			h.drain(t)

			for n := uint64(3); n <= head; n++ {
				b, err := h.store.PebbleStorage.GetBlock(context.Background(), n)
				require.NoError(t, err)
				require.Equal(t, 1, handledTimes(b.Hash), "stored block %d", n)
				if b.Hash != old[n].Hash {
					require.Zero(t, handledTimes(old[n].Hash), "rolled back block %d", n)
				}
			}
		})
	}
}

// declaredRanges answers the declared mode's reads with a log in each of
// blocks, and runs onRead once before answering.
type declaredRanges struct {
	source.Source
	blocks []*model.Block
	onRead func()
}

func (s *declaredRanges) LogsInRange(_ context.Context, from, to uint64) ([]*model.Log, error) {
	var out []*model.Log
	for _, b := range s.blocks {
		if b.Number >= from && b.Number <= to {
			out = append(out, &model.Log{BlockNumber: b.Number, BlockHash: b.Hash, TxHash: b.Hash})
		}
	}
	if s.onRead != nil {
		run := s.onRead
		s.onRead = nil
		run()
	}
	return out, nil
}

func (s *declaredRanges) Headers(_ context.Context, heights []uint64) (map[uint64]*model.Block, error) {
	out := map[uint64]*model.Block{}
	for _, n := range heights {
		for _, b := range s.blocks {
			if b.Number == n {
				out[n] = b
			}
		}
	}
	return out, nil
}

// TestDeclaredBackfillStepAcrossRollback rolls back while the declared mode
// reads a range: the step handles the blocks still in the gap only.
func TestDeclaredBackfillStepAcrossRollback(t *testing.T) {
	h := newBackfillHarness(t, 9)
	src := &declaredRanges{}
	for _, n := range []uint64{4, 7} {
		b, err := h.store.PebbleStorage.GetBlock(context.Background(), n)
		require.NoError(t, err)
		src.blocks = append(src.blocks, b)
	}
	src.onRead = func() { require.NoError(t, h.f.rollbackTo(context.Background(), h.store, 5)) }
	h.f.SetDeclared(true)
	h.f.SetSource(src)
	h.setGap(t, 3, 8)

	_, err := h.step()
	require.ErrorIs(t, err, errOutsideGap)
	require.Equal(t, &port.BlockRange{From: 5, To: 5}, h.gap(t))
	require.Equal(t, 1, handledTimes(src.blocks[0].Hash))
	require.Zero(t, handledTimes(src.blocks[1].Hash), "rolled back block 7")
	h.drain(t)
}

// TestBackfillStepRefusesUnusableGap: a gap a step can make no progress on
// is an error, and stays recorded.
func TestBackfillStepRefusesUnusableGap(t *testing.T) {
	for _, declared := range []bool{false, true} {
		h := newBackfillHarness(t, 9)
		h.f.SetDeclared(declared)
		h.f.SetSource(&declaredRanges{})
		h.setGap(t, 5, 3)
		done, err := h.step()
		require.False(t, done)
		require.ErrorIs(t, err, errUnusableGap, "declared %v", declared)
		require.Equal(t, &port.BlockRange{From: 5, To: 3}, h.gap(t))
	}
}

// TestCancelledBackfillStartsNoFurtherJob cancels during the first job.
func TestCancelledBackfillStartsNoFurtherJob(t *testing.T) {
	h := newBackfillHarness(t, 9)
	core, logs := observer.New(zapcore.InfoLevel)
	h.f.logger = zap.New(core)
	h.setGap(t, 3, 8)
	h.f.background() // bgCancel
	handled.onHandle = func() { h.f.bgCancel() }
	job := feature.BackfillJob{Feature: countingFeatureName, From: 3, To: 8, Online: true}
	require.NoError(t, h.f.startOnlineBackfill(context.Background(), []feature.BackfillJob{job, job}, h.p, h.store))
	h.f.WaitBackground()
	require.Equal(t, 1, logs.FilterMessage("Backfilling feature online").Len())
}
