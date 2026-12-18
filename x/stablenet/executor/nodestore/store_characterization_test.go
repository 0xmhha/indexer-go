package nodestore

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/0xmhha/indexer-go/execwire/retention"
)

// These tests pin the observable durable boundaries of the StableNet store
// flow (marker inside the node directory, one exclusive lease, direct rawdb
// access). They describe current behavior; they do not endorse it. The matching
// Arc flow is pinned in x/arc/nativestore.

var charPhases = []string{"intent", "copy", "candidate", "swap_intent", "old_rename", "new_rename", "cleanup_intent", "cleanup", "done"}

// charInterruptPhases is the subset interrupted and recovered for real: every
// journal phase (copy, swap, cleanup, done) and the boundary where the data
// path is absent. The file state at all nine hooks is pinned by the
// observation test; each hook's recovery is covered by the existing tests.
var charInterruptPhases = []string{"copy", "old_rename", "new_rename", "cleanup", "done"}

// charPhaseAfterInterrupt is the journal phase left behind by an interruption
// at each hook.
var charPhaseAfterInterrupt = map[string]string{
	"intent": "copy", "copy": "copy", "candidate": "copy",
	"swap_intent": "swap", "old_rename": "swap", "new_rename": "swap",
	"cleanup_intent": "cleanup", "cleanup": "cleanup", "done": "done",
}

type charState struct {
	Marker                string
	Data, Stage, Backup   bool
	DataFloor, StageFloor bool
	StageOwner            bool
}

func exists(path string) bool {
	_, e := os.Lstat(path)
	return e == nil
}

func observe(o Options) charState {
	instance := filepath.Join(o.DataDir, "indexer-stablenet")
	data := filepath.Join(instance, "chaindata")
	stage := filepath.Join(instance, ".execution-retention-new")
	s := charState{
		Data:       exists(data),
		Stage:      exists(stage),
		Backup:     exists(filepath.Join(instance, ".execution-retention-old")),
		DataFloor:  exists(filepath.Join(data, floorName)),
		StageFloor: exists(filepath.Join(stage, floorName)),
		StageOwner: exists(filepath.Join(stage, ownerName)),
	}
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

func TestCharacterizeStableNetFilesAtEachDurableBoundary(t *testing.T) {
	o, p, _ := fixture(t, false)
	got := map[string]charState{}
	e := compact(t.Context(), o, p, hooks{phase: func(at string) error {
		got[at] = observe(o)
		return nil
	}})
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]charState{
		"intent":         {Marker: "copy", Data: true},
		"copy":           {Marker: "copy", Data: true, Stage: true, StageOwner: true},
		"candidate":      {Marker: "copy", Data: true, Stage: true, StageOwner: true, StageFloor: true},
		"swap_intent":    {Marker: "swap", Data: true, Stage: true, StageOwner: true, StageFloor: true},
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
	// The marker and the lease live inside the node directory; the data,
	// stage and backup live in the instance directory below it.
	if !exists(filepath.Join(o.DataDir, ".execution-retention")) {
		t.Fatal("marker not inside the node directory")
	}
	if exists(filepath.Join(filepath.Dir(o.DataDir), ".node.execution-retention")) {
		t.Fatal("marker placed beside the node directory")
	}
	if !exists(filepath.Join(o.DataDir, ".execution-retention-lock")) {
		t.Fatal("lease file not inside the node directory")
	}
}

func TestCharacterizeStableNetInterruptionRecoveryAndRelease(t *testing.T) {
	for _, phase := range charInterruptPhases {
		t.Run(phase, func(t *testing.T) {
			o, p, _ := fixture(t, false)
			stop := errors.New("interrupted")
			e := compact(t.Context(), o, p, hooks{phase: func(at string) error {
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
			relErr := Release(t.Context(), o, p, receipt, release)
			if phase == "done" {
				if relErr != nil {
					t.Fatal("release at done:", relErr)
				}
				if exists(filepath.Join(o.DataDir, ".execution-retention")) {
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
			if e = Compact(t.Context(), o, p); e != nil {
				t.Fatal("same-permit recovery:", e)
			}
			if s, want := observe(o), (charState{Marker: "done", Data: true, DataFloor: true}); s != want {
				t.Fatalf("after recovery: %+v want %+v", s, want)
			}
			if !errors.Is(CheckStart(o.DataDir), ErrPending) {
				t.Fatal("done journal must still hold the node until release")
			}
			if e = Release(t.Context(), o, p, receipt, release); e != nil {
				t.Fatal(e)
			}
			if e = CheckStart(o.DataDir); e != nil {
				t.Fatal("node still held after release:", e)
			}
			if e = Release(t.Context(), o, p, receipt, release); e != nil {
				t.Fatal("release retry:", e)
			}
		})
	}
}

func TestCharacterizeStableNetPermitMismatchKeepsJournal(t *testing.T) {
	o, p, _ := fixture(t, false)
	stop := errors.New("interrupted")
	_ = compact(t.Context(), o, p, hooks{phase: func(at string) error {
		if at == "candidate" {
			return stop
		}
		return nil
	}})
	other := p
	other.Token[0]++
	if e := Compact(t.Context(), o, other); !errors.Is(e, ErrUnsafe) {
		t.Fatal("different permit:", e)
	}
	if got, _, e := Status(o); e != nil || got != p {
		t.Fatal("journal permit changed", e)
	}
}

func TestCharacterizeStableNetRejectsUnsafeLayoutWithoutWriting(t *testing.T) {
	type tc struct {
		name  string
		setup func(t *testing.T, o *Options)
		want  error // nil: any error
	}
	for _, c := range []tc{
		{"relative node dir", func(t *testing.T, o *Options) { o.DataDir = "node" }, ErrUnsafe},
		{"node dir not 0700", func(t *testing.T, o *Options) { chmod(t, o.DataDir, 0755) }, ErrUnsafe},
		{"missing freezer", func(t *testing.T, o *Options) {
			if e := os.RemoveAll(filepath.Join(o.DataDir, "indexer-stablenet", "chaindata", "ancient", "chain")); e != nil {
				t.Fatal(e)
			}
		}, ErrUnsafe},
		{"missing instance dir", func(t *testing.T, o *Options) {
			if e := os.RemoveAll(filepath.Join(o.DataDir, "indexer-stablenet")); e != nil {
				t.Fatal(e)
			}
		}, nil},
		{"stale stage without journal", func(t *testing.T, o *Options) {
			mkdir(t, filepath.Join(o.DataDir, "indexer-stablenet", ".execution-retention-new"))
		}, ErrUnsafe},
		{"stale backup without journal", func(t *testing.T, o *Options) {
			mkdir(t, filepath.Join(o.DataDir, "indexer-stablenet", ".execution-retention-old"))
		}, ErrUnsafe},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, p, _ := fixture(t, false)
			dir := o.DataDir
			c.setup(t, &o)
			e := Compact(t.Context(), o, p)
			if e == nil || (c.want != nil && !errors.Is(e, c.want)) {
				t.Fatal("accepted or wrong error:", e)
			}
			if exists(filepath.Join(dir, ".execution-retention")) {
				t.Fatal("journal written for an unsafe layout")
			}
		})
	}
	t.Run("control name allowed in node dir name", func(t *testing.T) {
		o, _, _ := fixture(t, false)
		moved := filepath.Join(filepath.Dir(o.DataDir), "x.execution-retention-y")
		if e := os.Rename(o.DataDir, moved); e != nil {
			t.Fatal(e)
		}
		o.DataDir = moved
		if _, _, _, _, e := paths(o); e != nil {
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

func TestCharacterizeStableNetCapacityRefusalLeavesJournalNotStage(t *testing.T) {
	o, p, _ := fixture(t, false)
	e := compact(t.Context(), o, p, hooks{free: func(string) (uint64, error) { return 0, nil }})
	if !errors.Is(e, ErrCapacity) {
		t.Fatal(e)
	}
	if s, want := observe(o), (charState{Marker: "copy", Data: true}); s != want {
		t.Fatalf("got %+v want %+v", s, want)
	}
	if !errors.Is(CheckStart(o.DataDir), ErrPending) {
		t.Fatal("capacity refusal reopened the node")
	}
}

// Unlike Arc, a pending-intent file inside the data does not block start; only
// the journal inside the node directory does. Inspect refuses under a journal.
func TestCharacterizeStableNetCheckStartReadsOnlyTheJournal(t *testing.T) {
	o, p, _ := fixture(t, false)
	path := filepath.Join(o.DataDir, "indexer-stablenet", "chaindata")
	for _, dir := range []string{o.DataDir, path} {
		if e := os.WriteFile(filepath.Join(dir, ".execution-retention-pending"), []byte("x"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := CheckStart(o.DataDir); e != nil {
		t.Fatal("pending-intent file must be ignored:", e)
	}
	stop := errors.New("interrupted")
	_ = compact(t.Context(), o, p, hooks{phase: func(at string) error {
		if at == "intent" {
			return stop
		}
		return nil
	}})
	if _, e := Inspect(t.Context(), o, p.Request.Chain, p.Request.Anchor); !errors.Is(e, ErrPending) {
		t.Fatal("inspect under a journal:", e)
	}
}

// The lease is one exclusive lock inside the node directory: a second run
// owner is refused (Arc shares run leases), and the file mode is not checked.
func TestCharacterizeStableNetLeaseIsExclusiveAndModeAgnostic(t *testing.T) {
	o, _, _ := fixture(t, false)
	a, e := AcquireRun(o.DataDir)
	if e != nil {
		t.Fatal(e)
	}
	b, e := AcquireRun(o.DataDir)
	if b != nil {
		_ = b.Close()
	}
	if !errors.Is(e, ErrPending) {
		t.Fatal("second run owner admitted:", e)
	}
	_ = a.Close()
	chmod(t, filepath.Join(o.DataDir, ".execution-retention-lock"), 0644)
	c, e := AcquireRun(o.DataDir)
	if e != nil {
		t.Fatal("lease file mode must not matter:", e)
	}
	_ = c.Close()
}
