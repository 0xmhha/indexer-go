package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

// IndexForCheck indexes the chain cfg names until block head is indexed
// and every online backfill has finished, and returns the keys under
// prefixes with their values. It is one indexing run of the determinism
// check (pkg/feature/featuretest.RequireDeterministic); the API is not served.
// A database whose newest block is no longer on the chain is rolled back
// when it starts.
func IndexForCheck(ctx context.Context, cfg *config.Config, head uint64, prefixes []string) (map[string][]byte, error) {
	return IndexForCheckReorg(ctx, cfg, head, prefixes, nil)
}

// IndexForCheckReorg is IndexForCheck for a chain that reorganizes under
// the running indexer: once block head is indexed, reorganize (nil: none)
// changes the chain and returns the number and hash of its new head, and
// the live loop, still running, rolls back and indexes until it has that
// block. The new head must be above head, since the live loop meets a
// reorganization in the block after its newest one; for the same reason it
// cannot leave a branch that reorganize made longer than the final one, and
// the call then ends with ctx.
func IndexForCheckReorg(ctx context.Context, cfg *config.Config, head uint64, prefixes []string,
	reorganize func() (uint64, common.Hash, error)) (map[string][]byte, error) {
	cfg.API.Enabled = false
	a, err := NewApp(cfg, zap.NewNop(), false, "")
	if err != nil {
		return nil, err
	}
	defer a.Shutdown()

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var runErr error
	go func() {
		defer close(done)
		runErr = a.fetcher.Run(runCtx)
	}()
	stop := func() { cancel(); <-done }
	defer stop() // before Shutdown closes the storage

	// waitFor waits until block height is indexed, with the given hash when
	// it is not zero.
	waitFor := func(height uint64, hash common.Hash) error {
		indexed := func(ctx context.Context) bool {
			h, err := a.storage.GetLatestHeight(ctx)
			if err != nil || h < height {
				return false
			}
			if hash == (common.Hash{}) {
				return true
			}
			b, err := a.storage.GetBlock(ctx, height)
			return err == nil && b.Hash == hash
		}
		failed := func(cause error) error {
			at := "no block"
			if h, err := a.storage.GetLatestHeight(context.WithoutCancel(ctx)); err == nil {
				at = fmt.Sprintf("block %d", h)
			}
			return fmt.Errorf("waiting for block %d, indexed %s: %w", height, at, cause)
		}
		for !indexed(ctx) {
			select {
			case <-done:
				return failed(fmt.Errorf("indexing stopped: %w", runErr))
			case <-ctx.Done():
				return failed(ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
		return nil
	}
	if err := waitFor(head, common.Hash{}); err != nil {
		return nil, err
	}
	if reorganize != nil {
		newHead, hash, err := reorganize()
		if err != nil {
			return nil, err
		}
		if err := waitFor(newHead, hash); err != nil {
			return nil, err
		}
	}
	stop()
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		return nil, runErr
	}
	a.fetcher.WaitBackground()

	kv, ok := a.storage.(port.KV)
	if !ok {
		return nil, errors.New("the storage has no key-value store")
	}
	out := map[string][]byte{}
	for _, p := range prefixes {
		err := kv.Scan(ctx, []byte(p), storage.PrefixEnd([]byte(p)), false, func(k, v []byte) bool {
			out[string(k)] = v
			return true
		})
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
	}
	return out, nil
}
