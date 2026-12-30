package storage

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func TestDeleteUnsynced(t *testing.T) {
	ctx := context.Background()
	cfg := DefaultConfig(t.TempDir())
	s, err := NewPebbleStorage(cfg)
	require.NoError(t, err)
	require.NoError(t, s.Put(ctx, []byte("removed"), []byte("1")))
	require.NoError(t, s.Put(ctx, []byte("kept"), []byte("1")))
	require.NoError(t, s.DeleteUnsynced(ctx, []byte("removed")))
	_, err = s.Get(ctx, []byte("removed"))
	require.ErrorIs(t, err, port.ErrNotFound)
	require.NoError(t, s.Close())
	require.Error(t, s.DeleteUnsynced(ctx, []byte("kept")), "the store is closed")

	cfg.ReadOnly = true
	s, err = NewPebbleStorage(cfg)
	require.NoError(t, err)
	defer func() { require.NoError(t, s.Close()) }()
	require.Error(t, s.DeleteUnsynced(ctx, []byte("kept")), "the store is read-only")
	_, err = s.Get(ctx, []byte("kept"))
	require.NoError(t, err)
}
