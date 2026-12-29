package anomaly_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/recovered"
	"github.com/0xmhha/indexer-go/pkg/anomaly"
)

// stub reports one finding per rule key about the block it is shown.
type stub struct {
	id     string
	rules  []string
	change func(*anomaly.FindingParams)
	err    error
}

func (s stub) ID() string               { return s.id }
func (stub) Version() string            { return "1" }
func (stub) Category() anomaly.Category { return anomaly.CategoryGovernance }
func (s stub) AnalyzeBlock(_ context.Context, v anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	if s.err != nil {
		return nil, s.err
	}
	var out []anomaly.Finding
	for _, rule := range s.rules {
		p := anomaly.FindingParams{DetectorID: s.id, DetectorVersion: "1", Category: s.Category(),
			Severity: anomaly.SeverityInfo, ChainID: v.ChainID(), BlockNumber: new(v.Number()), BlockHash: v.Hash(), RuleKey: rule}
		if s.change != nil {
			s.change(&p)
		}
		f, err := anomaly.NewFinding(p)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

type unnamed struct {
	stub
	version  string
	category anomaly.Category
}

func (u unnamed) Version() string            { return u.version }
func (u unnamed) Category() anomaly.Category { return u.category }

func TestNewRegistryRefusals(t *testing.T) {
	tests := []struct {
		name      string
		detectors []anomaly.Detector
		want      error
	}{
		{"duplicate id", []anomaly.Detector{stub{id: "a"}, stub{id: "b"}, stub{id: "a"}}, anomaly.ErrDuplicateDetector},
		{"nil", []anomaly.Detector{nil}, anomaly.ErrMissingDetector},
		{"no id", []anomaly.Detector{stub{}}, anomaly.ErrMissingDetector},
		{"no version", []anomaly.Detector{unnamed{stub{id: "a"}, "", anomaly.CategoryConsensus}}, anomaly.ErrMissingDetector},
		{"unknown category", []anomaly.Detector{unnamed{stub{id: "a"}, "1", "x"}}, anomaly.ErrUnknownValue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := anomaly.NewRegistry(tt.detectors...)
			require.ErrorIs(t, err, tt.want)
		})
	}
}

// hooked is a detector whose AnalyzeBlock is a function.
type hooked struct {
	stub
	analyze func(context.Context, anomaly.BlockAnalysisView) ([]anomaly.Finding, error)
}

func (h hooked) AnalyzeBlock(ctx context.Context, v anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	return h.analyze(ctx, v)
}

func TestNewRegistryRefusesTypedNil(t *testing.T) {
	_, err := anomaly.NewRegistry((*stub)(nil))
	require.ErrorIs(t, err, anomaly.ErrMissingDetector)
}

func TestNewRegistryRefusesText(t *testing.T) {
	for name, d := range map[string]anomaly.Detector{
		"id not UTF-8":     stub{id: "a\xff"},
		"id with NUL":      stub{id: "a\x00"},
		"version with NUL": unnamed{stub{id: "a"}, "1\x00", anomaly.CategoryConsensus},
	} {
		_, err := anomaly.NewRegistry(d)
		assert.ErrorIs(t, err, anomaly.ErrInvalidText, name)
	}
}

func TestRegistryRecoversPanic(t *testing.T) {
	r, err := anomaly.NewRegistry(hooked{stub{id: "bad"},
		func(context.Context, anomaly.BlockAnalysisView) ([]anomaly.Finding, error) { panic("boom") }})
	require.NoError(t, err)
	got, err := r.Analyze(context.Background(), testView(t))
	var panicked *recovered.PanicError
	require.ErrorAs(t, err, &panicked)
	assert.ErrorContains(t, err, "detector bad, block 7: panic: boom")
	assert.Nil(t, got)
}

func TestRegistryChecksContextAfterLastDetector(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, err := anomaly.NewRegistry(hooked{stub{id: "a"},
		func(context.Context, anomaly.BlockAnalysisView) ([]anomaly.Finding, error) { cancel(); return nil, nil }})
	require.NoError(t, err)
	_, err = r.Analyze(ctx, testView(t))
	require.ErrorIs(t, err, context.Canceled)
}

// A detector may keep the slice it returned: Analyze sorts a copy.
func TestRegistryLeavesReturnedSlice(t *testing.T) {
	v := testView(t)
	kept, err := stub{id: "a", rules: []string{"1", "2", "3", "4"}}.AnalyzeBlock(context.Background(), v)
	require.NoError(t, err)
	slices.SortFunc(kept, func(a, b anomaly.Finding) int { return strings.Compare(b.ID().String(), a.ID().String()) })
	want := slices.Clone(kept)
	r, err := anomaly.NewRegistry(hooked{stub{id: "a"},
		func(context.Context, anomaly.BlockAnalysisView) ([]anomaly.Finding, error) { return kept, nil }})
	require.NoError(t, err)
	got, err := r.Analyze(context.Background(), v)
	require.NoError(t, err)
	assert.NotEqual(t, want, got)
	assert.Equal(t, want, kept)
}

func testView(t *testing.T) anomaly.BlockAnalysisView {
	t.Helper()
	v, err := anomaly.NewBlockAnalysisView(blockInput())
	require.NoError(t, err)
	return v
}

func TestRegistryOrdersFindings(t *testing.T) {
	a, b := stub{id: "a", rules: []string{"1", "2", "3"}}, stub{id: "b", rules: []string{"3", "1"}}
	analyze := func(detectors ...anomaly.Detector) []anomaly.Finding {
		r, err := anomaly.NewRegistry(detectors...)
		require.NoError(t, err)
		got, err := r.Analyze(context.Background(), testView(t))
		require.NoError(t, err)
		return got
	}
	got := analyze(b, a)
	require.Len(t, got, 5)
	for i := 1; i < len(got); i++ {
		prev, next := got[i-1], got[i]
		assert.True(t, prev.DetectorID() < next.DetectorID() ||
			prev.DetectorID() == next.DetectorID() && prev.ID().String() < next.ID().String())
	}
	b.rules = []string{"1", "3"}
	a.rules = []string{"3", "2", "1"}
	assert.Equal(t, got, analyze(a, b))
}

func TestRegistryAnalyzeRefusals(t *testing.T) {
	boom := errors.New("boom")
	change := func(f func(*anomaly.FindingParams)) stub {
		return stub{id: "a", rules: []string{"r"}, change: f}
	}
	tests := []struct {
		name string
		d    anomaly.Detector
		want error
	}{
		{"detector error", stub{id: "a", err: boom}, boom},
		{"another detector id", change(func(p *anomaly.FindingParams) { p.DetectorID = "b" }), anomaly.ErrForeignFinding},
		{"another version", change(func(p *anomaly.FindingParams) { p.DetectorVersion = "2" }), anomaly.ErrForeignFinding},
		{"another category", change(func(p *anomaly.FindingParams) { p.Category = anomaly.CategoryConsensus }), anomaly.ErrForeignFinding},
		{"another chain", change(func(p *anomaly.FindingParams) { p.ChainID++ }), anomaly.ErrForeignFinding},
		{"another height", change(func(p *anomaly.FindingParams) { p.BlockNumber = new(uint64(1)) }), anomaly.ErrForeignFinding},
		{"another block", change(func(p *anomaly.FindingParams) { p.BlockHash = txHash }), anomaly.ErrForeignFinding},
		{"same finding twice", stub{id: "a", rules: []string{"r", "r"}}, anomaly.ErrDuplicateFinding},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := anomaly.NewRegistry(tt.d)
			require.NoError(t, err)
			got, err := r.Analyze(context.Background(), testView(t))
			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, got)
		})
	}
}

func TestRegistryAnalyzeInput(t *testing.T) {
	r, err := anomaly.NewRegistry(stub{id: "a"})
	require.NoError(t, err)
	_, err = r.Analyze(context.Background(), anomaly.BlockAnalysisView{})
	require.ErrorIs(t, err, anomaly.ErrMissingBlockHash)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = r.Analyze(ctx, testView(t))
	require.ErrorIs(t, err, context.Canceled)
}

// rewinding records the height it was told to go back to.
type rewinding struct {
	stub
	to   *[]string
	fail func() error
}

func (r rewinding) Rewind(height uint64) error {
	*r.to = append(*r.to, fmt.Sprint(r.id, "@", height))
	if r.fail != nil {
		return r.fail()
	}
	return nil
}

func TestRegistryRewind(t *testing.T) {
	var calls []string
	r, err := anomaly.NewRegistry(rewinding{stub: stub{id: "b"}, to: &calls}, stub{id: "c"},
		rewinding{stub: stub{id: "a"}, to: &calls, fail: func() error { return anomaly.ErrHistory }})
	require.NoError(t, err)
	err = r.Rewind(5)
	require.ErrorIs(t, err, anomaly.ErrHistory)
	assert.ErrorContains(t, err, "detector a")
	assert.Equal(t, []string{"a@5", "b@5"}, calls, "every detector is told, in id order")

	r, err = anomaly.NewRegistry(rewinding{stub: stub{id: "a"}, to: &calls, fail: func() error { panic("boom") }})
	require.NoError(t, err)
	var p *recovered.PanicError
	require.ErrorAs(t, r.Rewind(1), &p)
}
