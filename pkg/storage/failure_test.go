package storage

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
	"github.com/cockroachdb/pebble/vfs/errorfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/core/port/porttest"
)

// failingPebble returns a store whose table reads fail once arm is set. Its
// one table spans the whole keyspace, so that every lookup reads it.
func failingPebble(t *testing.T) (*PebbleStorage, *atomic.Bool) {
	t.Helper()
	dir := t.TempDir()
	db, err := pebble.Open(dir, &pebble.Options{})
	require.NoError(t, err)
	require.NoError(t, db.Set([]byte{0}, []byte("first"), pebble.Sync))
	require.NoError(t, db.Set([]byte{0xff, 0xff}, []byte("last"), pebble.Sync))
	require.NoError(t, db.Flush())
	require.NoError(t, db.Close())

	arm := &atomic.Bool{}
	fs := errorfs.Wrap(vfs.Default, errorfs.InjectorFunc(func(op errorfs.Op, path string) error {
		if arm.Load() && op.OpKind() == errorfs.OpKindRead {
			return porttest.ErrInjected
		}
		return nil
	}))
	cache := pebble.NewCache(0)
	defer cache.Unref()
	db, err = pebble.Open(dir, &pebble.Options{FS: fs, Cache: cache})
	require.NoError(t, err)
	t.Cleanup(func() { arm.Store(false); _ = db.Close() })
	return &PebbleStorage{db: db, config: DefaultConfig(dir), logger: zap.NewNop(), addrSeq: map[seqKey]uint64{}}, arm
}

func TestDriverFailuresAreMarked(t *testing.T) {
	injected := func(err error) bool { return errors.Is(err, porttest.ErrInjected) }
	t.Run("outside a block", func(t *testing.T) {
		s, arm := failingPebble(t)
		arm.Store(true)
		// A block left open by BeginBlock would block the following writers.
		n := porttest.RequireMarked(t, context.Background(), s, injected, "BeginBlock")
		assert.Greater(t, n, 60, "methods that reached the driver")
	})
	t.Run("in a block transaction", func(t *testing.T) {
		s, arm := failingPebble(t)
		ctx, tx, err := s.BeginBlock(context.Background())
		require.NoError(t, err)
		defer tx.Rollback()
		arm.Store(true)
		// BeginBlock would wait for the open transaction.
		n := porttest.RequireMarked(t, ctx, s, injected, "BeginBlock", "RollbackTo", "CaptureUpdate")
		assert.Greater(t, n, 50)
	})
	t.Run("what stays unmarked", func(t *testing.T) {
		s, _ := failingPebble(t)
		var marked *port.StoreError
		_, err := s.GetBlock(context.Background(), 7)
		assert.ErrorIs(t, err, port.ErrNotFound)
		assert.NotErrorAs(t, err, &marked)
		_, err = s.Get(context.Background(), []byte("absent"))
		assert.NotErrorAs(t, err, &marked)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = s.ReadIndexingPage(ctx, "", 1)
		assert.NotErrorAs(t, err, &marked)
	})
}

// TestUndecodableNumberIsServerFault: a stored number of the wrong length is a
// fault of the stored data, which the APIs answer with a fixed text.
func TestUndecodableNumberIsServerFault(t *testing.T) {
	_, err := DecodeUint64([]byte{1})
	var fault *model.DecodeError
	require.ErrorAs(t, err, &fault)
}
