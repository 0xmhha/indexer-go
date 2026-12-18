//go:build darwin || linux

package cowstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

var errTest = errors.New("cowstore test: unsafe")

var testFiles = Files{Unsafe: errTest}

type sample struct{ A int }

func TestSealedRoundTripAndTamper(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.json")
	if err := testFiles.WriteJSON(path, sample{A: 7}); err != nil {
		t.Fatal(err)
	}
	var got sample
	if err := testFiles.ReadJSON(path, &got); err != nil || got.A != 7 {
		t.Fatalf("read = %+v, %v", got, err)
	}
	data, _ := os.ReadFile(path)
	data[len(data)/2] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := testFiles.ReadJSON(path, &got); !errors.Is(err, errTest) {
		t.Fatalf("tampered read error = %v, want sentinel", err)
	}
}

func TestRegularRejectsLinksAndPrivateRejectsMode(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := testFiles.Regular(file); err != nil {
		t.Fatalf("regular: %v", err)
	}
	if err := testFiles.PrivateFile(file); !errors.Is(err, errTest) {
		t.Fatalf("0644 private error = %v", err)
	}
	link := filepath.Join(dir, "l")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if err := testFiles.Regular(link); !errors.Is(err, errTest) {
		t.Fatalf("symlink error = %v", err)
	}
}

func TestCopyTreeOwnerFile(t *testing.T) {
	const owner = ".owner"
	for _, preserve := range []bool{false, true} {
		src, dst := t.TempDir(), t.TempDir()
		for _, p := range []string{"a", owner, "d/b"} {
			full := filepath.Join(src, p)
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(p), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := testFiles.CopyTree(context.Background(), src, dst, owner, preserve); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"a", "d/b"} {
			if _, err := os.Stat(filepath.Join(dst, p)); err != nil {
				t.Fatalf("preserve=%v missing %s", preserve, p)
			}
		}
		_, err := os.Stat(filepath.Join(dst, owner))
		if preserve != (err == nil) {
			t.Fatalf("preserve=%v owner file err=%v", preserve, err)
		}
	}
}

func TestCopyTreeHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := testFiles.CopyTree(ctx, t.TempDir(), t.TempDir(), ".o", false); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestTreeBytesAndRemoveTree(t *testing.T) {
	root := filepath.Join(t.TempDir(), "t")
	if err := os.MkdirAll(filepath.Join(root, "d"), 0700); err != nil {
		t.Fatal(err)
	}
	for p, n := range map[string]int{"a": 3, "d/b": 5} {
		if err := os.WriteFile(filepath.Join(root, p), make([]byte, n), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := testFiles.TreeBytes(context.Background(), root); err != nil || n != 8 {
		t.Fatalf("bytes = %d, %v", n, err)
	}
	if err := SyncTree(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(root, "ln")); err != nil {
		t.Fatal(err)
	}
	if err := testFiles.RemoveTree(root); !errors.Is(err, errTest) {
		t.Fatalf("link tree removal error = %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal("tree removed despite link")
	}
}

func TestIdentityAndFreeBytes(t *testing.T) {
	dir := t.TempDir()
	id, err := testFiles.Identity(dir)
	if err != nil || !testFiles.SameDir(dir, id) {
		t.Fatalf("identity = %+v, %v", id, err)
	}
	if testFiles.SameDir(t.TempDir(), id) {
		t.Fatal("different directory matched")
	}
	if _, err = testFiles.Identity(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing directory accepted")
	}
	if n, err := testFiles.FreeBytes(dir); err != nil || n == 0 {
		t.Fatalf("free = %d, %v", n, err)
	}
}

// TestZeroFilesFailsClosed checks that a Files without a caller sentinel
// still refuses unsafe input instead of returning a nil error.
func TestZeroFilesFailsClosed(t *testing.T) {
	var zero Files
	dir := t.TempDir()
	file := filepath.Join(dir, "a.json")
	if err := zero.WriteJSON(file, sample{A: 1}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(file)
	data[len(data)/2] ^= 1
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	var got sample
	if err := zero.ReadJSON(file, &got); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("tampered read error = %v, want ErrUnsafe", err)
	}
	link := filepath.Join(dir, "l")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if err := zero.Regular(link); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("symlink error = %v, want ErrUnsafe", err)
	}
}
