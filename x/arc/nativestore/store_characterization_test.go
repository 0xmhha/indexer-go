package nativestore

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/0xmhha/indexer-go/execwire/retention"
)

// These tests pin the observable durable boundaries of the Arc store flow
// (marker beside the data directory, shared run lease, adapter-owned native
// access). They describe current behavior; they do not endorse it. The matching
// StableNet flow is pinned in x/stablenet/executor/nodestore.

var charPhases = []string{"intent", "copy", "candidate", "swap_intent", "old_rename", "new_rename", "cleanup_intent", "cleanup", "done"}

// charPhaseAfterInterrupt is the journal phase left behind by an interruption
// at each hook.
var charPhaseAfterInterrupt = map[string]string{
	"intent": "copy", "copy": "copy", "candidate": "copy",
	"swap_intent": "swap", "old_rename": "swap", "new_rename": "swap",
	"cleanup_intent": "cleanup", "cleanup": "cleanup", "done": "done",
}

type charState struct {
	Marker                   string
	Data, Stage, Backup      bool
	DataFloor, StageFloor    bool
	StageOwner               bool
	DataExpired, StageExpire bool
}

func exists(path string) bool {
	_, e := os.Lstat(path)
	return e == nil
}

func observe(t *testing.T, o Options) charState {
	t.Helper()
	parent := filepath.Dir(o.DataDir)
	base := "." + filepath.Base(o.DataDir) + ".execution-retention"
	s := charState{
		Data:   exists(o.DataDir),
		Stage:  exists(filepath.Join(parent, base+"-new")),
		Backup: exists(filepath.Join(parent, base+"-old")),
	}
	stage := filepath.Join(parent, base+"-new")
	s.DataFloor = exists(filepath.Join(o.DataDir, floorName))
	s.StageFloor = exists(filepath.Join(stage, floorName))
	s.StageOwner = exists(filepath.Join(stage, ownerName))
	s.DataExpired = exists(filepath.Join(o.DataDir, "EXPIRED"))
	s.StageExpire = exists(filepath.Join(stage, "EXPIRED"))
	if _, phase, e := Status(o); e == nil {
		s.Marker = phase
	}
	return s
}

func charRelease(t *testing.T, p retention.Permit) (retention.Receipt, retention.Release) {
	t.Helper()
	d, e := retention.Digest(p)
	if e != nil {
		t.Fatal(e)
	}
	r := retention.Receipt{Version: 1, PermitDigest: d, Node: true, Spool: true}
	rd, e := retention.Digest(r)
	if e != nil {
		t.Fatal(e)
	}
	return r, retention.Release{Version: 1, PermitDigest: d, ReceiptDigest: rd}
}

func TestCharacterizeArcFilesAtEachDurableBoundary(t *testing.T) {
	o, p := fixture(t)
	got := map[string]charState{}
	e := compact(context.Background(), o, p, hooks{phase: func(at string) error {
		got[at] = observe(t, o)
		return nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]charState{
		"intent":         {Marker: "copy", Data: true, DataExpired: true},
		"copy":           {Marker: "copy", Data: true, DataExpired: true, Stage: true, StageOwner: true, StageExpire: true},
		"candidate":      {Marker: "copy", Data: true, DataExpired: true, Stage: true, StageOwner: true, StageFloor: true},
		"swap_intent":    {Marker: "swap", Data: true, DataExpired: true, Stage: true, StageOwner: true, StageFloor: true},
		"old_rename":     {Marker: "swap", Stage: true, StageOwner: true, StageFloor: true, Backup: true},
		"new_rename":     {Marker: "swap", Data: true, DataFloor: true, Backup: true},
		"cleanup_intent": {Marker: "cleanup", Data: true, DataFloor: true, Backup: true},
		"cleanup":        {Marker: "cleanup", Data: true, DataFloor: true},
		"done":           {Marker: "done", Data: true, DataFloor: true},
	}
	for _, phase := range charPhases {
		if got[phase] != want[phase] {
			t.Errorf("%s: got %+v want %+v", phase, got[phase], want[phase])
		}
	}
	// The marker is a sibling of the data directory, never inside it.
	parent := filepath.Dir(o.DataDir)
	if !exists(filepath.Join(parent, ".native.execution-retention")) {
		t.Fatal("marker not beside the data directory")
	}
	if exists(filepath.Join(o.DataDir, ".native.execution-retention")) || exists(filepath.Join(o.DataDir, ".execution-retention")) {
		t.Fatal("marker placed inside the data directory")
	}
	info, e := os.Lstat(filepath.Join(parent, ".native.execution-retention-lock"))
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("lease file must be a private sibling:", e)
	}
	if exists(filepath.Join(o.DataDir, ".execution-retention-lock")) {
		t.Fatal("lease file placed inside the data directory")
	}
}

func TestCharacterizeArcInterruptionRecoveryAndRelease(t *testing.T) {
	for _, phase := range charPhases {
		t.Run(phase, func(t *testing.T) {
			o, p := fixture(t)
			stop := errors.New("interrupted")
			e := compact(context.Background(), o, p, hooks{phase: func(at string) error {
				if at == phase {
					return stop
				}
				return nil
			}})
			if !errors.Is(e, stop) {
				t.Fatal("not interrupted:", e)
			}
			if _, got, e := Status(o); e != nil || got != charPhaseAfterInterrupt[phase] {
				t.Fatalf("phase after interruption: %q %v", got, e)
			}
			if !errors.Is(CheckStart(o.DataDir), ErrPending) {
				t.Fatal("interruption reopened the node")
			}
			if l, e := AcquireRun(o.DataDir); !errors.Is(e, ErrPending) {
				if l != nil {
					_ = l.Close()
				}
				t.Fatal("run admitted under a pending journal:", e)
			}
			receipt, release := charRelease(t, p)
			relErr := Release(context.Background(), o, p, receipt, release)
			if phase == "done" {
				if relErr != nil {
					t.Fatal("release at done:", relErr)
				}
				if exists(filepath.Join(filepath.Dir(o.DataDir), ".native.execution-retention")) {
					t.Fatal("marker survived release")
				}
				return
			}
			if !errors.Is(relErr, ErrPending) {
				t.Fatal("release before the journal is done:", relErr)
			}
			if _, got, e := Status(o); e != nil || got != charPhaseAfterInterrupt[phase] {
				t.Fatal("failed release changed the journal:", got, e)
			}
			if e = Compact(context.Background(), o, p); e != nil {
				t.Fatal("same-permit recovery:", e)
			}
			s := observe(t, o)
			want := charState{Marker: "done", Data: true, DataFloor: true}
			if s != want {
				t.Fatalf("after recovery: %+v want %+v", s, want)
			}
			if !errors.Is(CheckStart(o.DataDir), ErrPending) {
				t.Fatal("done journal must still hold the node until release")
			}
			if e = Release(context.Background(), o, p, receipt, release); e != nil {
				t.Fatal(e)
			}
			if e = CheckStart(o.DataDir); e != nil {
				t.Fatal("node still held after release:", e)
			}
			if e = Release(context.Background(), o, p, receipt, release); e != nil {
				t.Fatal("release retry:", e)
			}
			if b, e := os.ReadFile(filepath.Join(o.DataDir, "CURRENT")); e != nil || string(b) != "state and code" {
				t.Fatal("live state changed:", e)
			}
		})
	}
}

func TestCharacterizeArcPermitMismatchKeepsJournal(t *testing.T) {
	o, p := fixture(t)
	stop := errors.New("interrupted")
	_ = compact(context.Background(), o, p, hooks{phase: func(at string) error {
		if at == "candidate" {
			return stop
		}
		return nil
	}})
	other := p
	other.Token[0]++
	if e := Compact(context.Background(), o, other); !errors.Is(e, ErrUnsafe) {
		t.Fatal("different permit:", e)
	}
	if got, _, e := Status(o); e != nil || got != p {
		t.Fatal("journal permit changed", e)
	}
}

func TestCharacterizeArcRejectsUnsafeLayoutWithoutWriting(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, o *Options)
	}
	for _, c := range []tc{
		{"relative data dir", func(t *testing.T, o *Options) { o.DataDir = "native" }},
		{"nil adapter", func(t *testing.T, o *Options) { o.Adapter = nil }},
		{"data dir not 0700", func(t *testing.T, o *Options) { chmod(t, o.DataDir, 0755) }},
		{"parent not 0700", func(t *testing.T, o *Options) { chmod(t, filepath.Dir(o.DataDir), 0755) }},
		{"stale stage without journal", func(t *testing.T, o *Options) {
			mkdir(t, filepath.Join(filepath.Dir(o.DataDir), ".native.execution-retention-new"))
		}},
		{"stale backup without journal", func(t *testing.T, o *Options) {
			mkdir(t, filepath.Join(filepath.Dir(o.DataDir), ".native.execution-retention-old"))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, p := fixture(t)
			parent := filepath.Dir(o.DataDir)
			c.setup(t, &o)
			if e := Compact(context.Background(), o, p); !errors.Is(e, ErrUnsafe) {
				t.Fatal("accepted:", e)
			}
			if exists(filepath.Join(parent, ".native.execution-retention")) {
				t.Fatal("journal written for an unsafe layout")
			}
			if b, e := os.ReadFile(filepath.Join(parent, "native", "EXPIRED")); e != nil || string(b) != "old body" {
				t.Fatal("source changed:", e)
			}
		})
	}
	t.Run("reserved control name", func(t *testing.T) {
		o, _ := fixture(t)
		o.DataDir = filepath.Join(filepath.Dir(o.DataDir), "x.execution-retention-y")
		if _, _, _, _, e := paths(o); !errors.Is(e, ErrUnsafe) {
			t.Fatal(e)
		}
	})
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if e := os.Chmod(path, mode); e != nil {
		t.Fatal(e)
	}
}
func mkdir(t *testing.T, path string) {
	t.Helper()
	if e := os.Mkdir(path, 0700); e != nil {
		t.Fatal(e)
	}
}

func TestCharacterizeArcCapacityRefusalLeavesJournalNotStage(t *testing.T) {
	o, p := fixture(t)
	e := compact(context.Background(), o, p, hooks{free: func(string) (uint64, error) { return 0, nil }})
	if !errors.Is(e, ErrCapacity) {
		t.Fatal(e)
	}
	want := charState{Marker: "copy", Data: true, DataExpired: true}
	if s := observe(t, o); s != want {
		t.Fatalf("got %+v want %+v", s, want)
	}
	if !errors.Is(CheckStart(o.DataDir), ErrPending) {
		t.Fatal("capacity refusal reopened the node")
	}
}

// Pending intent inside the data directory (a detached snapshot) blocks start
// even without a sibling journal; so does a dangling link of that name.
func TestCharacterizeArcCheckStartSeesPendingIntentInsideDataDir(t *testing.T) {
	o, _ := fixture(t)
	if e := CheckStart(o.DataDir); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("missing-target", filepath.Join(o.DataDir, ".execution-retention-pending")); e != nil {
		t.Fatal(e)
	}
	if e := CheckStart(o.DataDir); !errors.Is(e, ErrPending) {
		t.Fatal("pending intent ignored:", e)
	}
}

// The lease is a sibling file that must be exactly 0600; run leases share,
// the maintenance lease is exclusive.
func TestCharacterizeArcLeaseFileAndModes(t *testing.T) {
	o, _ := fixture(t)
	a, e := AcquireRun(o.DataDir)
	if e != nil {
		t.Fatal(e)
	}
	b, e := AcquireRun(o.DataDir)
	if e != nil {
		t.Fatal("run leases must share:", e)
	}
	_ = a.Close()
	_ = b.Close()
	lock := filepath.Join(filepath.Dir(o.DataDir), ".native.execution-retention-lock")
	chmod(t, lock, 0644)
	l, e := AcquireRun(o.DataDir)
	if l != nil {
		_ = l.Close()
	}
	if !errors.Is(e, ErrUnsafe) {
		t.Fatal("public lease file accepted:", e)
	}
}

type failingCloser struct{ err error }

func (c failingCloser) Close() error { return c.err }

// closeFailAdapter fails Close of the second Lock (the held source lock).
type closeFailAdapter struct {
	fixtureAdapter
	calls *int
	err   error
}

func (a closeFailAdapter) Lock(ctx context.Context, path string, r retention.Request) (io.Closer, error) {
	c, e := a.fixtureAdapter.Lock(ctx, path, r)
	*a.calls++
	if e == nil && *a.calls == 2 {
		return failingCloser{a.err}, nil
	}
	return c, e
}

// Arc releases the source lock BEFORE it writes the swap journal, so a failing
// close leaves the journal in "copy" with a complete candidate.
func TestCharacterizeArcSourceCloseFailureKeepsCopyPhase(t *testing.T) {
	o, p := fixture(t)
	calls := 0
	boom := errors.New("close failed")
	o.Adapter = closeFailAdapter{calls: &calls, err: boom}
	if e := Compact(context.Background(), o, p); !errors.Is(e, boom) {
		t.Fatal(e)
	}
	want := charState{Marker: "copy", Data: true, DataExpired: true, Stage: true, StageOwner: true, StageFloor: true}
	if s := observe(t, o); s != want {
		t.Fatalf("got %+v want %+v", s, want)
	}
	o.Adapter = fixtureAdapter{}
	if e := Compact(context.Background(), o, p); e != nil {
		t.Fatal("recovery:", e)
	}
}

// WithRetentionSnapshot needs a completed journal and keeps the exclusive
// lease for the whole callback.
func TestCharacterizeArcSnapshotNeedsDoneJournalAndHoldsLease(t *testing.T) {
	o, p := fixture(t)
	called := false
	if e := WithRetentionSnapshot(context.Background(), o, p, func(string) error { called = true; return nil }); e == nil || called {
		t.Fatal("snapshot without a journal:", e)
	}
	stop := errors.New("interrupted")
	_ = compact(context.Background(), o, p, hooks{phase: func(at string) error {
		if at == "cleanup" {
			return stop
		}
		return nil
	}})
	if e := WithRetentionSnapshot(context.Background(), o, p, func(string) error { called = true; return nil }); !errors.Is(e, ErrPending) || called {
		t.Fatal("snapshot before done:", e)
	}
	if e := Compact(context.Background(), o, p); e != nil {
		t.Fatal(e)
	}
	e := WithRetentionSnapshot(context.Background(), o, p, func(path string) error {
		if path != o.DataDir {
			t.Error("snapshot path", path)
		}
		l, e := AcquireRun(o.DataDir)
		if l != nil {
			_ = l.Close()
		}
		if !errors.Is(e, ErrPending) {
			t.Error("lease not held during snapshot:", e)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}
