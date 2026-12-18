package cowstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/execwire/retention"
)

// FileIdentity names a directory by device and inode.
type FileIdentity = retention.FileIdentity

// ErrUnsafe is returned for unsafe input when Files has no Unsafe sentinel.
var ErrUnsafe = errors.New("cowstore: unsafe input")

// Files applies the shared helpers with the caller's unsafe-input sentinel.
// The zero value is usable and reports unsafe input with ErrUnsafe.
type Files struct {
	// Unsafe is returned for links, foreign owners, oversized or tampered input.
	Unsafe error
}

// unsafe returns the caller's sentinel, or ErrUnsafe for the zero value, so
// a Files without a sentinel still fails closed.
func (s Files) unsafe() error {
	if s.Unsafe != nil {
		return s.Unsafe
	}
	return ErrUnsafe
}

// SameDir reports whether path is still the directory id names.
func (s Files) SameDir(path string, id FileIdentity) bool {
	got, e := s.Identity(path)
	return e == nil && got == id
}

// SyncDir flushes a directory.
func SyncDir(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}

type sealed struct {
	Data   json.RawMessage
	Digest execwire.Hash
}

// ReadJSON verifies the sealed envelope at path and decodes it into v.
func (s Files) ReadJSON(path string, v any) error {
	if e := s.Regular(path); e != nil {
		return e
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer func() { _ = f.Close() }()
	data, e := io.ReadAll(io.LimitReader(f, retention.MaxArtifact+1))
	if e != nil {
		return e
	}
	if len(data) > retention.MaxArtifact {
		return s.unsafe()
	}
	var envelope sealed
	if json.Unmarshal(data, &envelope) != nil || execwire.Hash(sha256.Sum256(envelope.Data)) != envelope.Digest || json.Unmarshal(envelope.Data, v) != nil {
		return s.unsafe()
	}
	canonical, e := json.Marshal(v)
	if e != nil || !bytes.Equal(canonical, envelope.Data) {
		return s.unsafe()
	}
	outer, e := json.Marshal(envelope)
	if e != nil || !bytes.Equal(outer, data) {
		return s.unsafe()
	}
	return nil
}

// WriteJSON atomically replaces path with a sealed envelope of v.
func (s Files) WriteJSON(path string, v any) error {
	blob, e := json.Marshal(v)
	if e != nil {
		return e
	}
	data, e := json.Marshal(sealed{Data: blob, Digest: execwire.Hash(sha256.Sum256(blob))})
	if e != nil {
		return e
	}
	if len(data) > retention.MaxArtifact {
		return s.unsafe()
	}
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".retention-")
	if e != nil {
		return e
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	if _, e = f.Write(data); e != nil {
		return e
	}
	if e = f.Sync(); e != nil {
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if _, e = os.Lstat(path); e == nil {
		if e = s.Regular(path); e != nil {
			return e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	return SyncDir(dir)
}

// TreeBytes sums the sizes of a tree of owner-checked regular files.
func (s Files) TreeBytes(ctx context.Context, path string) (uint64, error) {
	var total uint64
	count := 0
	e := filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		count++
		if count > 1<<20 {
			return s.unsafe()
		}
		if d.IsDir() {
			_, e = s.Identity(p)
			return e
		}
		if e = s.Regular(p); e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if info.Size() < 0 || uint64(info.Size()) > ^uint64(0)-total {
			return s.unsafe()
		}
		total += uint64(info.Size())
		return nil
	})
	return total, e
}

// ContextReader stops reading once Ctx ends.
type ContextReader struct {
	Ctx context.Context
	R   io.Reader
}

func (r ContextReader) Read(p []byte) (int, error) {
	if e := r.Ctx.Err(); e != nil {
		return 0, e
	}
	return r.R.Read(p)
}

// CopyTree copies a tree of owner-checked regular files into the existing
// directory dest. The file named ownerName is skipped unless preserveOwner.
func (s Files) CopyTree(ctx context.Context, source, dest, ownerName string, preserveOwner bool) error {
	return filepath.WalkDir(source, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		rel, e := filepath.Rel(source, path)
		if e != nil {
			return e
		}
		target := filepath.Join(dest, rel)
		if d.IsDir() {
			if _, e = s.Identity(path); e != nil {
				return e
			}
			if rel == "." {
				return nil
			}
			return os.Mkdir(target, 0700)
		}
		if rel == ownerName && !preserveOwner {
			return nil
		}
		if e = s.Regular(path); e != nil {
			return e
		}
		from, e := os.Open(path)
		if e != nil {
			return e
		}
		defer func() { _ = from.Close() }()
		to, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, copyErr := io.Copy(to, ContextReader{Ctx: ctx, R: from})
		return errors.Join(copyErr, to.Sync(), to.Close())
	})
}

// RemoveTree removes a tree after TreeBytes accepts it. Callers prove
// ownership/identity using the durable operation journal before entering here.
// Links and foreign owners are rejected before any file is removed.
func (s Files) RemoveTree(path string) error {
	if _, e := s.TreeBytes(context.Background(), path); e != nil {
		return e
	}
	return os.RemoveAll(path)
}

// SyncTree flushes every directory of a tree, deepest first.
func SyncTree(path string) error {
	var dirs []string
	if e := filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	}); e != nil {
		return e
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if e := SyncDir(dirs[i]); e != nil {
			return e
		}
	}
	return nil
}
