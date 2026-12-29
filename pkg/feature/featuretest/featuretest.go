// Package featuretest checks that features follow the determinism
// rules of docs/EXTENDING.md: the same chain gives the same stored data however
// it is indexed (from genesis, again, with a restart, by backfill after
// the feature is enabled late, and, when asked, through a chain
// reorganization), and the handler's source reads no clock,
// randomness, environment or network, and no "latest" node state.
package featuretest

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/app"
	"github.com/0xmhha/indexer-go/pkg/fetch"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// Check is what RequireDeterministic indexes and compares.
type Check struct {
	// Chain is indexed up to its head.
	Chain *testchain.Chain
	// Features are the features checked; Requires are further features
	// enabled in every run (for example records), whose data is checked
	// too when Prefixes cover it. With no Features the run that enables
	// them late is skipped: in the declared mode records cannot be off, so
	// it is checked as a requirement.
	Features, Requires []string
	// Settings are features.<name> sections, as the YAML would decode.
	Settings map[string]any
	// Prefixes are the key prefixes compared: the features' keyspace.
	Prefixes []string
	// Declared selects indexer.mode declared; Finality indexer.finality
	// ("" keeps the default).
	Declared bool
	Finality string // "confirmations" runs with 0 confirmations: Check has no number
	// Reorg, when set, adds a reorganization to the check. It is called
	// once, with Chain: it drops blocks with Chain.Reorg and adds a new
	// branch with other blocks that ends above the old head. It must drop
	// at most storage.UndoWindow blocks; the dropped blocks must have
	// stored something under Prefixes, and so must the new ones. Finality
	// "finalized" is refused: finalized blocks are not reorganized, and
	// with "confirmations" the reorganization runs with 0 confirmations. A
	// branch it makes and then drops must not be longer than the final one:
	// the indexer may index it and cannot come back.
	//
	// What a handler writes outside the block transaction is found only
	// under a key the new branch does not write again. A key by block hash
	// is such a key; a key by height is one only when, at a removed height,
	// the new branch has a block for which the handler stores nothing (an
	// empty block, for a handler of transactions or logs).
	Reorg func(*testchain.Chain)
}

// RequireDeterministic indexes c.Chain four ways and requires the keys under
// c.Prefixes to be the same each time:
//
//   - from genesis (the reference);
//   - from genesis again, into a new database: a handler that reads the
//     clock, randomness or state outside the chain differs;
//   - stopped half-way and restarted: a handler that keeps state in memory
//     differs;
//   - with Features enabled only after the head is indexed, so they are
//     backfilled (online when order-independent): a handler that depends
//     on the order blocks are processed in, or on live-only inputs, differs.
//
// Afterwards Chain has the head it had before.
//
// With c.Reorg there is a fifth way. The chain is reorganized while one
// indexer runs, which rolls back in its live loop, and while another is
// stopped, which rolls back after it starts again. Both must store what a
// new database that indexes only the new branch stores: a handler that
// keeps state in memory across a rollback, or leaves a key it wrote outside
// the block transaction (see Check.Reorg), differs. Chain then keeps the
// new branch, with its head visible, so the same Check cannot be run on it
// again.
//
// Only the keys under c.Prefixes are compared: not the events a handler
// publishes, on a block or on rollback (OnRollback), nor state that never
// reaches the prefixes. The check runs on PebbleDB, so the undo of
// PostgreSQL is not checked.
func RequireDeterministic(t testing.TB, c Check) {
	t.Helper()
	if c.Reorg != nil && c.Finality == fetch.FinalityFinalized {
		t.Fatalf("featuretest: finalized blocks are not reorganized; do not set Reorg with finality %q", c.Finality)
	}
	head := c.Chain.Head()
	left := head // the head the caller's chain is left with
	defer func() { c.Chain.SetHead(left) }()
	srv := testchain.NewServer(c.Chain)
	defer srv.Close()

	index := func(dir string, features bool, reorganize func() (uint64, common.Hash, error)) (map[string][]byte, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cfg, err := c.config(srv.URL(), dir, features)
		if err != nil {
			t.Fatalf("featuretest: configuration: %v", err)
		}
		return app.IndexForCheckReorg(ctx, cfg, c.Chain.Head(), c.Prefixes, reorganize)
	}
	run := func(dir string, features bool) map[string][]byte {
		t.Helper()
		keys, err := index(dir, features, nil)
		if err != nil {
			t.Fatalf("featuretest: indexing to block %d: %v", c.Chain.Head(), err)
		}
		return keys
	}
	dir := func(name string) string { return filepath.Join(t.TempDir(), name) }

	ref := run(dir("reference"), true)
	if len(ref) == 0 {
		t.Fatalf("featuretest: the features stored nothing under %v; the check would prove nothing", c.Prefixes)
	}
	requireSame(t, "indexed again", ref, run(dir("again"), true))

	restarted := dir("restarted")
	c.Chain.SetHead(head / 2)
	run(restarted, true)
	c.Chain.SetHead(head)
	requireSame(t, "stopped half-way and restarted", ref, run(restarted, true))

	if len(c.Features) > 0 {
		late := dir("enabled-late")
		run(late, false)
		requireSame(t, "enabled after indexing (backfill)", ref, run(late, true))
	}

	if c.Reorg == nil {
		return
	}
	stopped := dir("reorganized-while-stopped")
	run(stopped, true)

	var fork uint64
	var refused error
	running, err := index(dir("reorganized-while-running"), true, func() (uint64, common.Hash, error) {
		fork, refused = reorganize(c.Chain, c.Reorg)
		left = c.Chain.Head()
		return left, c.Chain.Block(left).Block.Hash(), refused
	})
	if refused != nil {
		t.Fatalf("featuretest: %v", refused)
	}
	if err != nil {
		t.Fatalf("featuretest: indexing through the reorganization: %v", err)
	}
	resumed := run(stopped, true)
	fresh := run(dir("new-branch"), true)

	// What the blocks both branches share store tells whether the removed
	// and the new blocks stored anything.
	c.Chain.SetHead(fork)
	shared := run(dir("shared"), true)
	c.Chain.SetHead(left)
	if maps.EqualFunc(ref, shared, bytes.Equal) {
		t.Fatalf("featuretest: the removed blocks left nothing under %v; the reorganization would prove nothing", c.Prefixes)
	}
	if maps.EqualFunc(fresh, shared, bytes.Equal) {
		t.Fatalf("featuretest: the new blocks stored nothing under %v; the reorganization would prove nothing", c.Prefixes)
	}
	requireSame(t, "reorganized while running", fresh, running)
	requireSame(t, "reorganized while stopped", fresh, resumed)
}

// reorganize changes chain with change and returns the last block both
// branches share. It refuses a change the check cannot use.
func reorganize(chain *testchain.Chain, change func(*testchain.Chain)) (uint64, error) {
	head := chain.Head()
	old := make([]common.Hash, head+1)
	for n := range old {
		old[n] = chain.Block(uint64(n)).Block.Hash()
	}
	change(chain)
	newHead := chain.Head()
	fork := uint64(0)
	for n := uint64(1); n <= min(head, newHead) && chain.Block(n).Block.Hash() == old[n]; n++ {
		fork = n
	}
	switch {
	case fork == head:
		return 0, fmt.Errorf("the Reorg removed no block up to head %d", head)
	case newHead <= head:
		return 0, fmt.Errorf("the new branch of the Reorg ends at block %d; it must end above the old head %d", newHead, head)
	case head-fork > storage.UndoWindow:
		return 0, fmt.Errorf("the Reorg removes %d blocks, more than the undo window of %d", head-fork, storage.UndoWindow)
	}
	return fork, nil
}

func (c Check) config(endpoint, dir string, features bool) (*config.Config, error) {
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = endpoint
	cfg.RPC.Timeout = 5 * time.Second
	cfg.Database.Path = dir
	cfg.Indexer.ChunkSize = 1 // retry delay 200ms
	if c.Declared {
		cfg.Indexer.Mode = config.ModeDeclared
	}
	if c.Finality != "" {
		cfg.Indexer.Finality = c.Finality
	}
	cfg.Features = map[string]config.FeatureConfig{}
	for name, s := range c.Settings {
		if err := cfg.SetFeatureSettings(name, s); err != nil {
			return nil, err
		}
	}
	enable := func(name string, on bool) {
		fc := cfg.Features[name]
		fc.Enabled = &on
		cfg.Features[name] = fc
	}
	for _, n := range c.Requires {
		enable(n, true)
	}
	for _, n := range c.Features {
		enable(n, features)
	}
	return cfg, nil
}

// requireSame fails with the first differences between two key sets.
func requireSame(t testing.TB, how string, want, got map[string][]byte) {
	t.Helper()
	var diffs []string
	for k, v := range want {
		g, ok := got[k]
		switch {
		case !ok:
			diffs = append(diffs, fmt.Sprintf("missing %s", printable(k)))
		case !bytes.Equal(v, g):
			diffs = append(diffs, fmt.Sprintf("differs %s:\n    reference %s\n    %s %s", printable(k), short(v), how, short(g)))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			diffs = append(diffs, fmt.Sprintf("extra %s", printable(k)))
		}
	}
	if len(diffs) == 0 {
		return
	}
	sort.Strings(diffs)
	if len(diffs) > 10 {
		diffs = append(diffs[:10], fmt.Sprintf("... %d more", len(diffs)-10))
	}
	t.Fatalf("featuretest: not deterministic: %s stores other data than indexing from genesis:\n  %s", how, strings.Join(diffs, "\n  "))
}

func printable(k string) string { return fmt.Sprintf("%q", k) }

func short(v []byte) string {
	if len(v) > 96 {
		return fmt.Sprintf("%q... (%d bytes)", v[:96], len(v))
	}
	return fmt.Sprintf("%q", v)
}
