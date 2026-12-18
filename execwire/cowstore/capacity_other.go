//go:build !darwin && !linux

package cowstore

// FreeBytes is unsupported on this platform.
func (s Files) FreeBytes(string) (uint64, error) { return 0, s.unsafe() }
