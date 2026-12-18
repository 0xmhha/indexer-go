package nodestore

// design-f2a 4절: 결정 전 동작, 통합 때 바뀔 수 있다.
//
// 이 파일의 단언은 설계서가 "우연?"으로 분류한 차이를 그대로 고정한다.
// 통합 PR이 두 흐름을 더 엄격한 쪽으로 맞추면 여기가 실패할 수 있다.
// 그것은 안전 신호가 아니다. 결정을 기록하면서 이 파일만 고친다.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// design-f2a 4절 3번: a reserved control name in the node directory name is
// accepted (Arc refuses it).
func TestDivergenceStableNetAcceptsReservedControlName(t *testing.T) {
	o, _, _ := fixture(t, false)
	moved := filepath.Join(filepath.Dir(o.DataDir), "x.execution-retention-y")
	if e := os.Rename(o.DataDir, moved); e != nil {
		t.Fatal(e)
	}
	o.DataDir = moved
	if _, _, e := Status(o); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("layout must be accepted; only the missing journal is expected:", e)
	}
}

// design-f2a 4절 2번: the lease file mode is not checked (Arc requires 0600).
func TestDivergenceStableNetLeaseFileModeIsNotChecked(t *testing.T) {
	o, _, _ := fixture(t, false)
	a, e := AcquireRun(o.DataDir)
	if e != nil {
		t.Fatal(e)
	}
	_ = a.Close()
	chmod(t, filepath.Join(o.DataDir, ".execution-retention-lock"), 0644)
	c, e := AcquireRun(o.DataDir)
	if e != nil {
		t.Fatal("lease file mode must not matter:", e)
	}
	_ = c.Close()
}

// design-f2a 4절 (pending-intent): a pending-intent file does not block start
// (Arc's CheckStart refuses it).
func TestDivergenceStableNetIgnoresPendingIntentFile(t *testing.T) {
	o, _, _ := fixture(t, false)
	path := filepath.Join(o.DataDir, "indexer-stablenet", "chaindata")
	for _, dir := range []string{o.DataDir, path} {
		if e := os.WriteFile(filepath.Join(dir, ".execution-retention-pending"), []byte("x"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := CheckStart(o.DataDir); e != nil {
		t.Fatal("pending-intent file must be ignored:", e)
	}
}
