package featuretest_test

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/feature/featuretest"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// counter is a test feature that stores, per block, how many blocks it has
// counted, and keeps the total both in the store and in memory. What it
// does when a block is rolled back is rollback.
type counter struct {
	name     string
	rollback func(*total)
}

// total is the in-memory copy of a counter's stored total.
type total struct {
	n      uint64
	loaded bool
}

func (p counter) Name() string         { return "featuretest." + p.name }
func (counter) Requires() []string     { return nil }
func (counter) OrderIndependent() bool { return true }
func (p counter) prefix() string       { return "/x/featuretest/" + p.name + "/" }

func (p counter) Register(r feature.Registrar) error {
	kv, ok := r.Deps().Storage.(port.KV)
	if !ok {
		return errors.New("the storage has no key-value store")
	}
	t := &total{}
	sum := []byte(p.prefix() + "total")
	r.OnBlock(feature.BlockHandlerFunc(func(ctx context.Context, b *feature.Block) error {
		if !t.loaded {
			v, err := kv.Get(ctx, sum)
			switch {
			case err == nil:
				t.n = binary.BigEndian.Uint64(v)
			case !errors.Is(err, port.ErrNotFound):
				return err
			}
			t.loaded = true
		}
		t.n++
		value := binary.BigEndian.AppendUint64(nil, t.n)
		if err := kv.Put(ctx, sum, value); err != nil {
			return err
		}
		return kv.Put(ctx, binary.BigEndian.AppendUint64([]byte(p.prefix()), b.Model.Number), value)
	}))
	r.OnRollback(rollbackFunc(func() { p.rollback(t) }))
	return nil
}

type rollbackFunc func()

func (f rollbackFunc) HandleRollback(context.Context, *port.OrphanedBlock) ([]events.Event, error) {
	f()
	return nil, nil
}

// outside is a test feature that writes outside the block transaction, so a
// rollback does not undo it.
type outside struct{}

func (outside) Name() string           { return "featuretest.outside" }
func (outside) Requires() []string     { return nil }
func (outside) OrderIndependent() bool { return true }

func (outside) Register(r feature.Registrar) error {
	kv, ok := r.Deps().Storage.(port.KV)
	if !ok {
		return errors.New("the storage has no key-value store")
	}
	r.OnBlock(feature.BlockHandlerFunc(func(_ context.Context, b *feature.Block) error {
		key := append([]byte("/x/featuretest/outside/"), b.Model.Hash[:]...)
		return kv.Put(context.Background(), key, binary.BigEndian.AppendUint64(nil, b.Model.Number))
	}))
	return nil
}

// byHeight writes outside the block transaction with a key by height, and
// nothing for a block whose extra data is "quiet".
type byHeight struct{}

func (byHeight) Name() string           { return "featuretest.byheight" }
func (byHeight) Requires() []string     { return nil }
func (byHeight) OrderIndependent() bool { return true }

func (byHeight) Register(r feature.Registrar) error {
	kv, ok := r.Deps().Storage.(port.KV)
	if !ok {
		return errors.New("the storage has no key-value store")
	}
	r.OnBlock(feature.BlockHandlerFunc(func(_ context.Context, b *feature.Block) error {
		if string(b.Model.Extra) == "quiet" {
			return nil
		}
		key := binary.BigEndian.AppendUint64([]byte("/x/featuretest/byheight/"), b.Model.Number)
		return kv.Put(context.Background(), key, b.Model.Hash[:])
	}))
	return nil
}

// oldOnly stores the blocks above 8 that have no extra data: those of the
// old branch of newBranch, none of the new one.
type oldOnly struct{}

func (oldOnly) Name() string           { return "featuretest.oldonly" }
func (oldOnly) Requires() []string     { return nil }
func (oldOnly) OrderIndependent() bool { return true }

func (oldOnly) Register(r feature.Registrar) error {
	kv, ok := r.Deps().Storage.(port.KV)
	if !ok {
		return errors.New("the storage has no key-value store")
	}
	r.OnBlock(feature.BlockHandlerFunc(func(ctx context.Context, b *feature.Block) error {
		if b.Model.Number > 8 && len(b.Model.Extra) > 0 {
			return nil
		}
		return kv.Put(ctx, binary.BigEndian.AppendUint64([]byte("/x/featuretest/oldonly/"), b.Model.Number), b.Model.Hash[:])
	}))
	return nil
}

var (
	// cached forgets its in-memory total when a block is rolled back.
	cachedCounter = counter{name: "cached", rollback: func(t *total) { t.loaded = false }}
	// stale keeps its in-memory total across a rollback.
	staleCounter = counter{name: "stale", rollback: func(*total) {}}
	// unloaded takes rolled-back blocks off a total it may not have read
	// yet, as after a restart.
	unloadedCounter = counter{name: "unloaded", rollback: func(t *total) { t.n--; t.loaded = true }}
)

func init() {
	for _, f := range []feature.Feature{cachedCounter, staleCounter, unloadedCounter, outside{}, byHeight{}, oldOnly{}} {
		feature.Register(f)
	}
}

// branch drops the blocks above keep and adds n others.
func branch(keep uint64, n int) func(*testchain.Chain) {
	return func(ch *testchain.Chain) {
		ch.Reorg(keep)
		for range n {
			ch.AddBlockWithExtra([]byte("new"))
		}
	}
}

func checkOf(name string, blocks int) featuretest.Check {
	ch := testchain.NewChain(testchain.DefaultChainID, nil)
	for range blocks {
		ch.AddBlock()
	}
	return featuretest.Check{Chain: ch, Features: []string{"featuretest." + name}, Prefixes: []string{"/x/featuretest/" + name + "/"}}
}

func TestRequireDeterministicAcrossReorg(t *testing.T) {
	if testing.Short() {
		t.Skip("long: indexes six chains up to ten times each, one past the undo window")
	}
	for _, name := range []string{"hash", "cached"} {
		t.Run(name+" passes", func(t *testing.T) {
			c := checkOf(name, 12)
			c.Reorg = branch(8, 6)
			featuretest.RequireDeterministic(t, c)
			assert.Equal(t, uint64(14), c.Chain.Head(), "the chain keeps the new branch")
		})
	}
	for _, wrong := range []struct{ name, run string }{
		{"stale", "reorganized while running"},
		{"outside", "reorganized while running"},
		{"unloaded", "reorganized while stopped"},
	} {
		t.Run(wrong.name+" is caught only when "+wrong.run, func(t *testing.T) {
			c := checkOf(wrong.name, 12)
			featuretest.RequireDeterministic(t, c) // the four other ways pass
			c.Reorg = branch(8, 6)
			msg := failure(t, func(tb testing.TB) { featuretest.RequireDeterministic(tb, c) })
			require.NotEmpty(t, msg, "the check passed")
			assert.Contains(t, msg, "not deterministic: "+wrong.run)
		})
	}
	// A key by height outside the block transaction is written again by the
	// new branch, unless one of its blocks stores nothing at a removed height.
	t.Run("a key by height written outside passes a branch that writes every height", func(t *testing.T) {
		c := checkOf("byheight", 12)
		c.Reorg = branch(8, 6)
		featuretest.RequireDeterministic(t, c)
	})
	t.Run("and is caught by a branch with a quiet block", func(t *testing.T) {
		c := checkOf("byheight", 12)
		c.Reorg = func(ch *testchain.Chain) {
			ch.Reorg(8)
			ch.AddBlockWithExtra([]byte("quiet"))
			for range 5 {
				ch.AddBlockWithExtra([]byte("new"))
			}
		}
		msg := failure(t, func(tb testing.TB) { featuretest.RequireDeterministic(tb, c) })
		assert.Contains(t, msg, "not deterministic: reorganized while running")
		assert.Contains(t, msg, "extra")
	})
	t.Run("the whole undo window", func(t *testing.T) {
		c := checkOf("hash", storage.UndoWindow+2)
		c.Reorg = branch(2, storage.UndoWindow+1)
		featuretest.RequireDeterministic(t, c)
	})
}

func TestRequireDeterministicRefusesReorg(t *testing.T) {
	block := func(prefix string, n uint64) string { return string(binary.BigEndian.AppendUint64([]byte(prefix), n)) }
	for _, c := range []struct {
		name    string
		feature string
		blocks  int
		change  func(*featuretest.Check)
		want    string
		long    bool // skipped under -short
	}{
		{"that does nothing", "hash", 12, func(c *featuretest.Check) { c.Reorg = func(*testchain.Chain) {} }, "removed no block", false},
		{"that rebuilds the same blocks", "hash", 12, func(c *featuretest.Check) {
			c.Reorg = func(ch *testchain.Chain) {
				ch.Reorg(8)
				for range 6 {
					ch.AddBlock()
				}
			}
		}, "removed no block", true},
		{"that is not longer", "hash", 12, func(c *featuretest.Check) { c.Reorg = branch(8, 4) }, "must end above", true},
		{"deeper than the undo window", "hash", storage.UndoWindow + 3, func(c *featuretest.Check) { c.Reorg = branch(2, storage.UndoWindow+2) }, "undo window", true},
		{"of blocks that stored nothing", "hash", 12, func(c *featuretest.Check) {
			c.Reorg = branch(8, 6)
			c.Prefixes = []string{block(c.Prefixes[0], 1)}
		}, "removed blocks left nothing", false},
		{"whose new blocks store nothing", "oldonly", 12, func(c *featuretest.Check) { c.Reorg = branch(8, 6) }, "new blocks stored nothing", true},
		{"with finalized blocks only", "hash", 12, func(c *featuretest.Check) {
			c.Reorg = branch(8, 6)
			c.Finality = "finalized"
		}, "finalized", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if testing.Short() && c.long {
				t.Skip("long: indexes a chain up to nine times")
			}
			check := checkOf(c.feature, c.blocks)
			c.change(&check)
			msg := failure(t, func(tb testing.TB) { featuretest.RequireDeterministic(tb, check) })
			assert.Contains(t, msg, c.want)
		})
	}
}
