//go:build !darwin && !linux

package cowstore

// Identity is unsupported on this platform.
func (s Files) Identity(string) (FileIdentity, error) { return FileIdentity{}, s.unsafe() }

// Regular is unsupported on this platform.
func (s Files) Regular(string) error { return s.unsafe() }

// PrivateFile is unsupported on this platform.
func (s Files) PrivateFile(string) error { return s.unsafe() }
