//go:build darwin || linux

package cowstore

import "syscall"

// FreeBytes returns the bytes available to unprivileged writers under path.
func (s Files) FreeBytes(path string) (uint64, error) {
	var stat syscall.Statfs_t
	if e := syscall.Statfs(path, &stat); e != nil {
		return 0, e
	}
	if stat.Bsize <= 0 {
		return 0, s.unsafe()
	}
	blocks, size := uint64(stat.Bavail), uint64(stat.Bsize)
	if blocks > ^uint64(0)/size {
		return 0, s.unsafe()
	}
	return blocks * size, nil
}
