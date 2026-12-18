package storage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

// A failed Open has no DB to close, so the disk health checking filesystem
// Pebble wraps around its default one must be stopped by the caller.
func TestNewPebbleStorageOpenFailureStopsBackgroundWork(t *testing.T) {
	// Scope the check to goroutines started by this test.
	scope := goleak.IgnoreCurrent()

	parent := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(parent, []byte("not a directory"), 0o600))
	for range 3 {
		s, err := NewPebbleStorage(DefaultConfig(filepath.Join(parent, "db")))
		require.Error(t, err)
		require.Nil(t, s)
	}

	goleak.VerifyNone(t, scope)
}

// Initialization can fail after Open succeeded; the filesystem must be
// stopped on that path too.
func TestNewPebbleStorageInitFailureStopsBackgroundWork(t *testing.T) {
	scope := goleak.IgnoreCurrent()

	cfg := DefaultConfig(filepath.Join(t.TempDir(), "bad-counter"))
	s, err := NewPebbleStorage(cfg)
	require.NoError(t, err)
	require.NoError(t, s.db.Set(TransactionCountKey(), []byte{1}, nil))
	require.NoError(t, s.Close())

	s, err = NewPebbleStorage(cfg)
	require.ErrorContains(t, err, "load transaction count")
	require.Nil(t, s)

	goleak.VerifyNone(t, scope)
}

// Close stops the filesystem after a successful open.
func TestPebbleStorageCloseStopsBackgroundWork(t *testing.T) {
	scope := goleak.IgnoreCurrent()

	s, err := NewPebbleStorage(DefaultConfig(filepath.Join(t.TempDir(), "db")))
	require.NoError(t, err)
	require.NoError(t, s.Close())
	require.NoError(t, s.Close())

	goleak.VerifyNone(t, scope)
}
