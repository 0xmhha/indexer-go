package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func flow(t testing.TB, s Store, root common.Address, limits FlowLimits) *Flow {
	t.Helper()
	got, err := newFacade(t, s, Options{}).FundFlow(context.Background(), root, limits)
	require.NoError(t, err)
	return got
}

// edges writes each edge as "from>to amount", with addr(n) written as n.
func edges(f *Flow) []string {
	name := func(a common.Address) int64 { return new(big.Int).SetBytes(a[:]).Int64() - 0x1000 }
	out := []string{}
	for _, e := range f.Edges {
		s := fmt.Sprintf("%d>%d %s", name(e.From), name(e.To), e.Amount)
		if e.Asset == AssetToken {
			s += fmt.Sprintf(" token %d", name(*e.Token))
		}
		out = append(out, s)
	}
	return out
}

func left(f *Flow) map[Omission]Left {
	out := map[Omission]Left{}
	for _, l := range f.Left {
		out[l.Reason] = l
	}
	return out
}

func TestFundFlowCutsDepth(t *testing.T) {
	s := newFake()
	for i := range 5 {
		s.send(addr(i), addr(i+1), 10)
	}
	for _, depth := range []int{0, 3, 4, 100} {
		got := flow(t, s, addr(0), FlowLimits{MaxDepth: depth})
		assert.Equal(t, 3, got.MaxDepth, "asked %d", depth)
		assert.Equal(t, []string{"0>1 10", "1>2 10", "2>3 10"}, edges(got), "asked %d", depth)
		assert.Len(t, got.Nodes, 4)
		assert.True(t, got.Truncated)
		assert.Equal(t, Left{Reason: OmittedDepth, Nodes: 1}, left(got)[OmittedDepth])
	}
	one := flow(t, s, addr(0), FlowLimits{MaxDepth: 1})
	assert.Equal(t, []string{"0>1 10"}, edges(one))
}

func TestFundFlowCutsEdges(t *testing.T) {
	s := newFake()
	for i := 1; i <= 30; i++ {
		s.send(addr(0), addr(i), 1)
	}
	tests := []struct{ asked, max, edges, dropped int }{
		{asked: 0, max: 100, edges: 30},
		{asked: 1000, max: 100, edges: 30},
		{asked: 10, max: 10, edges: 10, dropped: 20},
	}
	for _, tt := range tests {
		got := flow(t, s, addr(0), FlowLimits{MaxEdges: tt.asked, MaxDepth: 1})
		assert.Equal(t, tt.max, got.MaxEdges, "asked %d", tt.asked)
		assert.Len(t, got.Edges, tt.edges)
		assert.Equal(t, tt.dropped, left(got)[OmittedEdges].Edges)
	}
	// The newest edges are the ones kept.
	got := flow(t, s, addr(0), FlowLimits{MaxEdges: 2, MaxDepth: 3})
	assert.Equal(t, []string{"0>29 1", "0>30 1"}, edges(got))
	assert.Contains(t, left(got), OmittedEdges)
}

func TestFundFlowShapes(t *testing.T) {
	token := addr(900)
	s := newFake()
	s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(1), 7)  // summed with the one before
	s.send(addr(1), addr(0), 3)  // a cycle
	s.send(addr(1), addr(1), 2)  // a self transfer
	s.send(addr(2), addr(0), 11) // into the root
	s.send(addr(0), addr(3), 0)  // moves nothing
	failed := s.send(addr(0), addr(4), 9)
	s.receipts[failed.Hash].Status = 0
	s.transfer(token, addr(0), addr(2), 100)
	s.transfer(token, addr(2), addr(0), 40)
	s.transfer(token, addr(0), addr(0), 1)

	tests := []struct {
		name   string
		limits FlowLimits
		want   []string
	}{
		{name: "out", limits: FlowLimits{MaxDepth: 2},
			want: []string{"0>0 1 token 900", "0>1 12", "0>2 100 token 900", "1>0 3", "1>1 2", "2>0 11", "2>0 40 token 900"}},
		{name: "out is the default and one deep", limits: FlowLimits{MaxDepth: 1},
			want: []string{"0>0 1 token 900", "0>1 12", "0>2 100 token 900"}},
		{name: "in", limits: FlowLimits{Direction: DirectionIn, MaxDepth: 1},
			want: []string{"0>0 1 token 900", "1>0 3", "2>0 11", "2>0 40 token 900"}},
		{name: "both", limits: FlowLimits{Direction: DirectionBoth, MaxDepth: 1},
			want: []string{"0>0 1 token 900", "0>1 12", "0>2 100 token 900", "1>0 3", "2>0 11", "2>0 40 token 900"}},
		{name: "block range", limits: FlowLimits{MaxDepth: 1, FromBlock: 2, ToBlock: 8},
			want: []string{"0>1 7", "0>2 100 token 900"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, edges(flow(t, s, addr(0), tt.limits)))
		})
	}
}

func TestFundFlowReadsAreBounded(t *testing.T) {
	r := relational()
	s := r.fakeStore
	// Every account of the graph has a long history.
	for i := range 4000 {
		s.send(addr(0), addr(1+i%90), 1)
	}
	for i := range 4000 {
		s.send(addr(1+i%90), addr(100+i%200), 1)
		s.transfer(addr(900), addr(1+i%90), addr(100+i%200), 1)
	}
	for name, store := range map[string]Store{"listed": s, "queried": r} {
		s.calls, s.rows = 0, 0
		got := flow(t, store, addr(0), FlowLimits{Direction: DirectionBoth})
		assert.Contains(t, left(got), OmittedReads, name)
		assert.LessOrEqual(t, s.rows, maxFlowRows, name)
		assert.LessOrEqual(t, s.calls, maxFlowNodesRead*callsPerFlowNode+2, name)
		assert.LessOrEqual(t, len(got.Edges), MaxFlowEdges, name)
	}
}

func TestFundFlowIsTheSameEachTime(t *testing.T) {
	s := newFake()
	for i := range 200 {
		s.send(addr(i%7), addr((i*3+1)%23), int64(i+1))
		s.transfer(addr(900+i%3), addr(i%7), addr(i%11), 1)
	}
	encode := func() string {
		data, err := json.Marshal(flow(t, s, addr(0), FlowLimits{Direction: DirectionBoth, MaxEdges: 40}))
		require.NoError(t, err)
		return string(data)
	}
	first := encode()
	for range 30 {
		require.Equal(t, first, encode())
	}
}

func TestFundFlowWithoutTheIndexes(t *testing.T) {
	s := newFake()
	s.send(addr(0), addr(1), 5)
	s.transfer(addr(900), addr(0), addr(2), 1)
	s.states = map[string]port.FeatureState{"token.transfers": {Active: true}, "address.index": {Through: 1}}
	got := flow(t, s, addr(0), FlowLimits{})
	assert.Equal(t, []string{"0>2 1 token 900"}, edges(got))
	assert.Equal(t, []SectionState{
		{Name: SectionNative, Reason: ReasonIncomplete},
		{Name: SectionTransfers, Available: true},
	}, got.Sections)

	bare := flow(t, struct{ Store }{s}, addr(0), FlowLimits{})
	assert.Empty(t, bare.Edges)
	assert.Equal(t, []SectionState{
		{Name: SectionNative, Reason: ReasonNotSupported},
		{Name: SectionTransfers, Reason: ReasonNotSupported},
	}, bare.Sections)
}

func TestFundFlowRefusesBadLimits(t *testing.T) {
	s := newFake()
	s.send(addr(0), addr(1), 5)
	for _, limits := range []FlowLimits{
		{Direction: "sideways"}, {MaxDepth: -1}, {MaxEdges: -1}, {FromBlock: 2, ToBlock: 1},
	} {
		_, err := newFacade(t, s, Options{}).FundFlow(context.Background(), addr(0), limits)
		assert.ErrorIs(t, err, ErrInvalidRequest, "%+v", limits)
	}
}

func TestFundFlowStopsOnErrors(t *testing.T) {
	boom := errors.New("disk")
	t.Run("query", func(t *testing.T) {
		s := relational()
		s.send(addr(0), addr(1), 5)
		s.onCall = func(call string) error {
			if call == "query" {
				return boom
			}
			return nil
		}
		got, err := newFacade(t, s, Options{}).FundFlow(context.Background(), addr(0), FlowLimits{})
		assert.ErrorIs(t, err, boom)
		assert.Nil(t, got)
	})
	for _, name := range []string{"height", "features", "index", "txs", "receipts", "transfers"} {
		t.Run(name, func(t *testing.T) {
			s := newFake()
			s.send(addr(0), addr(1), 5)
			s.onCall = func(call string) error {
				if call == name {
					return boom
				}
				return nil
			}
			got, err := newFacade(t, s, Options{}).FundFlow(context.Background(), addr(0), FlowLimits{})
			assert.ErrorIs(t, err, boom)
			assert.Nil(t, got)
		})
	}
	t.Run("canceled", func(t *testing.T) {
		s := newFake()
		s.send(addr(0), addr(1), 5)
		ctx, cancel := context.WithCancel(context.Background())
		s.onCall = func(call string) error {
			if call == "index" {
				cancel()
			}
			return nil
		}
		_, err := newFacade(t, s, Options{}).FundFlow(ctx, addr(0), FlowLimits{})
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 3, s.calls, "no read after the one that saw the cancellation")
	})
}

// FuzzFundFlow builds graphs from the input, two bytes an edge, with cycles,
// self edges and repeats.
func FuzzFundFlow(f *testing.F) {
	f.Add([]byte{0, 1, 1, 0, 1, 1}, uint8(0), 0, 0)
	f.Add([]byte{0, 1, 1, 2, 2, 3, 3, 4, 4, 0}, uint8(2), 9, 3)
	f.Fuzz(func(t *testing.T, graph []byte, direction uint8, depth, maxEdges int) {
		graph = graph[:min(len(graph), 600)]
		r := relational()
		s := r.fakeStore
		for i := 0; i+1 < len(graph); i += 2 {
			from, to := addr(int(graph[i]%64)), addr(int(graph[i+1]%64))
			if i%6 == 0 {
				s.transfer(addr(900+int(graph[i]%2)), from, to, int64(graph[i]))
			} else {
				s.send(from, to, int64(graph[i+1]%5))
			}
		}
		limits := FlowLimits{Direction: []Direction{DirectionOut, DirectionIn, DirectionBoth}[direction%3],
			MaxDepth: max(depth, 0), MaxEdges: max(maxEdges, 0)}
		got := flow(t, s, addr(0), limits)

		require.LessOrEqual(t, len(got.Edges), got.MaxEdges)
		require.LessOrEqual(t, got.MaxEdges, MaxFlowEdges)
		require.LessOrEqual(t, got.MaxDepth, MaxFlowDepth)
		depths := map[common.Address]int{}
		for _, n := range got.Nodes {
			_, again := depths[n.Address]
			require.False(t, again, "a node is listed once")
			require.LessOrEqual(t, n.Depth, got.MaxDepth)
			depths[n.Address] = n.Depth
		}
		seen := map[string]bool{}
		for _, e := range got.Edges {
			key := fmt.Sprint(e.From, e.To, e.Asset, e.Token)
			if e.Token != nil {
				key = fmt.Sprint(e.From, e.To, e.Asset, *e.Token)
			}
			require.False(t, seen[key], "an edge is listed once")
			seen[key] = true
			require.Contains(t, depths, e.From)
			require.Contains(t, depths, e.To)
		}
		require.Equal(t, len(got.Left) > 0, got.Truncated)
		data, err := json.Marshal(got)
		require.NoError(t, err)
		require.LessOrEqual(t, len(data), MaxAnswerBytes)
		again, err := json.Marshal(flow(t, s, addr(0), limits))
		require.NoError(t, err)
		require.Equal(t, string(data), string(again))

		// Where the histories fit the windows, both reads give one graph.
		queried := flow(t, r, addr(0), limits)
		require.LessOrEqual(t, len(queried.Edges), queried.MaxEdges)
		if _, cut := left(got)[OmittedReads]; !cut {
			got.Windows, queried.Windows = nil, nil
			require.Equal(t, got, queried)
		}
	})
}
