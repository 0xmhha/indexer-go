package nativestore

// design-f2a 4절: 결정 전 동작, 통합 때 바뀔 수 있다.
//
// 이 파일의 단언은 설계서가 "우연?"으로 분류한 차이를 그대로 고정한다.
// 통합 PR이 두 흐름을 더 엄격한 쪽으로 맞추면 여기가 실패할 수 있다.
// 그것은 안전 신호가 아니다. 결정을 기록하면서 이 파일만 고친다.

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/0xmhha/indexer-go/execwire/retention"
)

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

// design-f2a 4절 1번. Arc releases the source lock BEFORE it writes the swap journal, so a failing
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
