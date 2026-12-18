//go:build darwin || linux

package nativestore

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
)

func takeLease(dataDir string) (*os.File, error)    { return lease(dataDir, unix.LOCK_EX) }
func takeRunLease(dataDir string) (*os.File, error) { return lease(dataDir, unix.LOCK_SH) }
func lease(dataDir string, mode int) (*os.File, error) {
	path := filepath.Join(filepath.Dir(dataDir), "."+filepath.Base(dataDir)+".execution-retention-lock")
	fd, e := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), path)
	if e = PrivateFile(path); e != nil {
		_ = f.Close()
		return nil, e
	}
	if e = unix.Flock(fd, mode|unix.LOCK_NB); e != nil {
		_ = f.Close()
		return nil, ErrPending
	}
	return f, nil
}
