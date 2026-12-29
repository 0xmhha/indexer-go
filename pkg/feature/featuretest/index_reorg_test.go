package featuretest_test

import (
	"context"
	"encoding/binary"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/pkg/app"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// hooked is a test feature that calls hook for each block, which may fail
// the block, and stores the block's hash.
type hooked struct{}

var hook atomic.Pointer[func(*feature.Block) error]

func (hooked) Name() string           { return "featuretest.hooked" }
func (hooked) Requires() []string     { return nil }
func (hooked) OrderIndependent() bool { return true }

func (hooked) Register(r feature.Registrar) error {
	kv, ok := r.Deps().Storage.(port.KV)
	if !ok {
		return errors.New("the storage has no key-value store")
	}
	r.OnBlock(feature.BlockHandlerFunc(func(ctx context.Context, b *feature.Block) error {
		if h := hook.Load(); h != nil {
			if err := (*h)(b); err != nil {
				return err
			}
		}
		return kv.Put(ctx, binary.BigEndian.AppendUint64([]byte("/x/featuretest/hooked/"), b.Model.Number), b.Model.Hash[:])
	}))
	return nil
}

func init() { feature.Register(hooked{}) }

// indexHooked indexes a chain of 12 blocks with the hooked feature and
// reorganizes it with change while the indexer runs.
func indexHooked(t *testing.T, ctx context.Context, h func(*feature.Block) error, change func(*testchain.Chain) error) error {
	t.Helper()
	ch := testchain.NewChain(testchain.DefaultChainID, nil)
	for range 12 {
		ch.AddBlock()
	}
	srv := testchain.NewServer(ch)
	t.Cleanup(srv.Close)
	hook.Store(&h)
	t.Cleanup(func() { hook.Store(nil) })

	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	cfg.Database.Path = filepath.Join(t.TempDir(), "db")
	cfg.Indexer.ChunkSize = 1
	on := true
	cfg.Features = map[string]config.FeatureConfig{"featuretest.hooked": {Enabled: &on}}
	_, err := app.IndexForCheckReorg(ctx, cfg, ch.Head(), []string{"/x/featuretest/hooked/"}, func() (uint64, common.Hash, error) {
		if err := change(ch); err != nil {
			return 0, common.Hash{}, err
		}
		return ch.Head(), ch.Block(ch.Head()).Block.Hash(), nil
	})
	return err
}

// replace drops the blocks above 8 and adds n blocks with extra data.
func replace(ch *testchain.Chain, n int, extra string) {
	ch.Reorg(8)
	for range n {
		ch.AddBlockWithExtra([]byte(extra))
	}
}

func TestIndexForCheckReorgErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	t.Run("a block of the new branch that fails names the heights", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		err := indexHooked(t, ctx, func(b *feature.Block) error {
			if len(b.Model.Extra) == 0 {
				return nil
			}
			cancel() // give up at the first failure
			return errors.New("refused")
		}, func(ch *testchain.Chain) error { replace(ch, 6, "new"); return nil })
		require.ErrorIs(t, err, context.Canceled)
		assert.ErrorContains(t, err, "waiting for block 14, indexed block 8")
	})

	t.Run("a longer branch left behind is not taken for the new one", func(t *testing.T) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		indexed := make(chan struct{})
		var once sync.Once
		err := indexHooked(t, ctx, func(b *feature.Block) error {
			if b.Model.Number == 18 {
				once.Do(func() { close(indexed) })
			}
			return nil
		}, func(ch *testchain.Chain) error {
			replace(ch, 10, "first") // head 18
			select {
			case <-indexed:
			case <-ctx.Done():
				return ctx.Err()
			}
			replace(ch, 6, "second") // head 14
			// The indexer cannot come back from the longer branch.
			time.AfterFunc(time.Second, cancel)
			return nil
		})
		require.Error(t, err, "indexing returned the longer branch's blocks")
		assert.ErrorContains(t, err, "waiting for block 14")
	})

	t.Run("a failed reorganization stops the indexer", func(t *testing.T) {
		failed := errors.New("no new branch")
		err := indexHooked(t, ctx, func(*feature.Block) error { return nil },
			func(*testchain.Chain) error { return failed })
		require.ErrorIs(t, err, failed)
		stacks := make([]byte, 1<<20)
		running := strings.Contains(string(stacks[:runtime.Stack(stacks, true)]), "(*Fetcher).Run(")
		assert.False(t, running, "the fetcher still runs after the storage is closed")
	})
}
