//go:build !darwin && !linux

package cowstore

// Identity is unsupported on this platform.
func (s Files) Identity(string) (FileIdentity, error) { return FileIdentity{}, s.Unsafe }

// Regular is unsupported on this platform.
func (s Files) Regular(string) error { return s.Unsafe }

// PrivateFile is unsupported on this platform.
func (s Files) PrivateFile(string) error { return s.Unsafe }
