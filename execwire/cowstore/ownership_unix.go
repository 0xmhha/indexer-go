//go:build darwin || linux

package cowstore

import (
	"os"
	"syscall"
)

// Identity returns the identity of a directory owned by the effective user.
func (s Files) Identity(path string) (FileIdentity, error) {
	info, e := os.Lstat(path)
	if e != nil {
		return FileIdentity{}, e
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || st.Uid != uint32(os.Geteuid()) {
		return FileIdentity{}, s.unsafe()
	}
	return FileIdentity{Device: uint64(st.Dev), Inode: st.Ino}, nil
}

// Regular rejects links, foreign owners and files with more than one name.
func (s Files) Regular(path string) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
		return s.unsafe()
	}
	return nil
}

// PrivateFile rejects foreign ownership, links and public artifact inputs.
func (s Files) PrivateFile(path string) error {
	if e := s.Regular(path); e != nil {
		return e
	}
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if info.Mode().Perm() != 0600 {
		return s.unsafe()
	}
	return nil
}
