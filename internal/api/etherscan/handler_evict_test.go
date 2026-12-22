package etherscan

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

// Removing one job takes a different path from removing several; both take
// the jobs that finished earliest and leave pending ones.
func TestEvictFinishedOrder(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		calls []int
		want  []string
		ok    bool
	}{
		{"one at a time", []int{1, 1}, []string{"pending", "third"}, true},
		{"two at once", []int{2}, []string{"pending", "third"}, true},
		{"all finished", []int{3}, []string{"pending"}, true},
		{"more than finished", []int{4}, []string{"first", "pending", "second", "third"}, false},
		{"one with none finished left", []int{3, 1}, []string{"pending"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandler(newMockStorage(), nil, zap.NewNop())
			t.Cleanup(h.Close)
			for i, id := range []string{"first", "second", "third"} {
				h.jobs[id] = &VerificationJob{GUID: id, Status: jobStatusPass, FinishedAt: base.Add(time.Duration(i) * time.Second)}
			}
			h.jobs["pending"] = &VerificationJob{GUID: "pending", Status: jobStatusPending}

			var ok bool
			for _, n := range tt.calls {
				h.jobsMu.Lock()
				ok = h.evictFinishedLocked(n)
				h.jobsMu.Unlock()
			}

			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, slices.Sorted(maps.Keys(h.jobs)))
		})
	}
}
