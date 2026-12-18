//go:build darwin || linux

package nodestore

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
)

func takeLease(dataDir string) (*os.File, error) {
	path := filepath.Join(dataDir, ".execution-retention-lock")
	fd, e := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(fd), path)
	if e = regular(path); e != nil {
		_ = f.Close()
		return nil, e
	}
	if e = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); e != nil {
		_ = f.Close()
		return nil, ErrPending
	}
	return f, nil
}
