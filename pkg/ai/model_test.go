package ai

import (
	"bytes"
	"cmp"
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The model below computes a fund flow from the documented rules over the
// whole of the fake's history, without the facade's reading code.

type modelMove struct {
	from, to, token common.Address
	asset           AssetKind
	value           int64
	block           uint64
}

type modelEdge struct {
	From, To, Token common.Address
	Asset           AssetKind
	Amount          string
	Transfers       int
	First, Last     uint64
	Depth           int
	Partial         bool
}

type modelFlow struct {
	Nodes []Node
	Edges []modelEdge
	Left  []Left
}

func newest[T any](items []T, limit int) ([]T, bool) {
	out := slices.Clone(items)
	slices.Reverse(out)
	if len(out) > limit {
		return out[:limit], true
	}
	return out, false
}

func (s *fakeStore) modelNative(node common.Address, limits FlowLimits, queried bool) ([]modelMove, bool) {
	move := func(h common.Hash) (modelMove, bool) {
		tx, receipt := s.txs[h], s.receipts[h]
		to := tx.To
		if to == nil {
			to = receipt.ContractAddress
		}
		ok := receipt.Status == model.ReceiptStatusSuccessful && tx.Value.Sign() > 0
		return modelMove{from: tx.From, to: *to, asset: AssetNative, value: tx.Value.Int64(), block: tx.BlockNumber}, ok
	}
	listed := s.index[node]
	if queried {
		listed = slices.DeleteFunc(slices.Clone(listed), func(h common.Hash) bool {
			m, ok := move(h)
			switch {
			case !ok || m.block < limits.FromBlock || m.block > limits.ToBlock:
				return true
			case limits.Direction == DirectionOut:
				return m.from != node
			case limits.Direction == DirectionIn:
				return s.txs[h].To == nil || m.to != node
			}
			return false
		})
	}
	hashes, more := newest(listed, 50)
	if c := s.created[node]; c != nil && limits.Direction != DirectionOut && !slices.Contains(hashes, c.TransactionHash) {
		hashes = append(hashes, c.TransactionHash)
	}
	var moves []modelMove
	for _, h := range hashes {
		if m, ok := move(h); ok {
			moves = append(moves, m)
		}
	}
	return moves, more
}

func (s *fakeStore) modelTokens(node common.Address, sent bool, limits FlowLimits, queried bool) ([]modelMove, bool) {
	list := s.received[node]
	if sent {
		list = s.sent[node]
	}
	more := false
	if queried {
		list = slices.DeleteFunc(slices.Clone(list), func(t *port.ERC20Transfer) bool {
			return t.Value.Sign() == 0 || t.BlockNumber < limits.FromBlock || t.BlockNumber > limits.ToBlock
		})
		list, more = newest(list, 50)
	} else {
		if len(list) > 100 {
			list, more = list[:100], true
		}
		list = slices.DeleteFunc(slices.Clone(list), func(t *port.ERC20Transfer) bool { return t.Value.Sign() == 0 })
		if len(list) > 50 {
			list, more = list[:50], true
		}
	}
	moves := make([]modelMove, len(list))
	for i, t := range list {
		moves[i] = modelMove{from: t.From, to: t.To, token: t.ContractAddress, asset: AssetToken,
			value: t.Value.Int64(), block: t.BlockNumber}
	}
	return moves, more
}

// modelNode sums the moves of one node, the latest edge first.
func (s *fakeStore) modelNode(node common.Address, limits FlowLimits, queried bool) ([]modelEdge, bool) {
	type key struct {
		from, to, token common.Address
		asset           AssetKind
	}
	sums := map[key]*modelEdge{}
	anyMore := false
	add := func(moves []modelMove, more bool, skip func(modelMove) bool) {
		anyMore = anyMore || more
		for _, m := range moves {
			follows := limits.Direction != DirectionIn && m.from == node || limits.Direction != DirectionOut && m.to == node
			if !follows || m.block < limits.FromBlock || m.block > limits.ToBlock || skip != nil && skip(m) {
				continue
			}
			k := key{m.from, m.to, m.token, m.asset}
			e := sums[k]
			if e == nil {
				e = &modelEdge{From: m.from, To: m.to, Token: m.token, Asset: m.asset, Amount: "0", First: m.block, Last: m.block}
				sums[k] = e
			}
			total, _ := new(big.Int).SetString(e.Amount, 10)
			e.Amount = total.Add(total, big.NewInt(m.value)).String()
			e.Transfers++
			e.First, e.Last = min(e.First, m.block), max(e.Last, m.block)
			e.Partial = e.Partial || more
		}
	}
	moves, more := s.modelNative(node, limits, queried)
	add(moves, more, nil)
	if limits.Direction != DirectionIn {
		moves, more = s.modelTokens(node, true, limits, queried)
		add(moves, more, nil)
	}
	if limits.Direction != DirectionOut {
		moves, more = s.modelTokens(node, false, limits, queried)
		add(moves, more, func(m modelMove) bool { return limits.Direction == DirectionBoth && m.from == node })
	}
	var out []modelEdge
	for _, e := range sums {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b modelEdge) int { return cmp.Or(cmp.Compare(b.Last, a.Last), compareEnds(a, b)) })
	return out, anyMore
}

func compareEnds(a, b modelEdge) int {
	return cmp.Or(bytes.Compare(a.From[:], b.From[:]), bytes.Compare(a.To[:], b.To[:]),
		cmp.Compare(a.Asset, b.Asset), bytes.Compare(a.Token[:], b.Token[:]))
}

func (s *fakeStore) modelFlow(root common.Address, limits FlowLimits, queried bool) modelFlow {
	if limits.ToBlock == 0 || limits.ToBlock > s.height {
		limits.ToBlock = s.height
	}
	depths := map[common.Address]int{root: 0}
	var edges []modelEdge
	level := []common.Address{root}
	read, fullNodes, dropped, cut := 0, 0, 0, 0
	for depth := 1; depth <= limits.MaxDepth && len(level) > 0; depth++ {
		var next []common.Address
		for _, node := range level {
			if len(edges) == limits.MaxEdges {
				fullNodes++
				continue
			}
			if read == 32 {
				cut++
				continue
			}
			read++
			found, more := s.modelNode(node, limits, queried)
			if more {
				cut++
			}
			for _, e := range found {
				i := slices.IndexFunc(edges, func(o modelEdge) bool { return compareEnds(o, e) == 0 })
				if i >= 0 {
					old := edges[i]
					if e.Transfers > old.Transfers || e.Transfers == old.Transfers && old.Partial && !e.Partial {
						e.Depth = old.Depth
						edges[i] = e
					}
					continue
				}
				if len(edges) == limits.MaxEdges {
					dropped++
					continue
				}
				e.Depth = depth
				edges = append(edges, e)
				other := e.To
				if other == node {
					other = e.From
				}
				if _, known := depths[other]; !known {
					depths[other] = depth
					if other != (common.Address{}) {
						next = append(next, other)
					}
				}
			}
		}
		slices.SortFunc(next, func(a, b common.Address) int { return bytes.Compare(a[:], b[:]) })
		level = next
	}
	out := modelFlow{Edges: edges, Left: []Left{}}
	for a, d := range depths {
		out.Nodes = append(out.Nodes, Node{Address: a, Depth: d})
	}
	slices.SortFunc(out.Nodes, func(a, b Node) int {
		return cmp.Or(cmp.Compare(a.Depth, b.Depth), bytes.Compare(a.Address[:], b.Address[:]))
	})
	slices.SortFunc(out.Edges, func(a, b modelEdge) int { return cmp.Or(cmp.Compare(a.Depth, b.Depth), compareEnds(a, b)) })
	for _, l := range []Left{{Reason: OmittedDepth, Nodes: len(level)}, {Reason: OmittedEdges, Edges: dropped, Nodes: fullNodes},
		{Reason: OmittedReads, Nodes: cut}} {
		if l.Nodes > 0 || l.Edges > 0 {
			out.Left = append(out.Left, l)
		}
	}
	return out
}

func asModel(f *Flow) modelFlow {
	out := modelFlow{Nodes: f.Nodes, Left: f.Left}
	for _, e := range f.Edges {
		m := modelEdge{From: e.From, To: e.To, Asset: e.Asset, Amount: string(e.Amount), Transfers: e.Transfers,
			First: e.FirstBlock, Last: e.LastBlock, Depth: e.Depth, Partial: e.Partial}
		if e.Token != nil {
			m.Token = *e.Token
		}
		out.Edges = append(out.Edges, m)
	}
	return out
}

// history builds events among accounts, the zero address one of them: sends,
// some failed or of nothing, token transfers of two tokens and deployments.
func history(r *rand.Rand, accounts, events, tokenShare int) *relationalFake {
	s := relational()
	account := func() common.Address {
		n := r.IntN(accounts)
		// One account is busy.
		if r.IntN(3) == 0 {
			n = 0
		}
		if n == accounts-1 {
			return common.Address{}
		}
		return addr(n)
	}
	for range events {
		switch from, to := account(), account(); {
		case r.IntN(100) < tokenShare:
			value := int64(r.IntN(4))
			if r.IntN(2) == 0 && events > 300 {
				value = 0
			}
			s.transfer(addr(900+r.IntN(2)), from, to, value)
		case r.IntN(20) == 0 && s.created[to] == nil && to != from:
			s.create(from, to, int64(r.IntN(3)), r.IntN(4) != 0)
		default:
			tx := s.send(from, to, int64(r.IntN(4)))
			if r.IntN(8) == 0 {
				s.receipts[tx.Hash].Status = 0
			}
		}
	}
	return s
}

func TestFundFlowMatchesTheModel(t *testing.T) {
	shapes := []struct {
		name                      string
		cases                     int
		accounts, events, percent int
	}{
		{name: "small", cases: 150, accounts: 6, events: 30, percent: 35},
		{name: "wide", cases: 40, accounts: 70, events: 260, percent: 30},
		{name: "past the windows", cases: 25, accounts: 4, events: 900, percent: 55},
		{name: "past the scan", cases: 8, accounts: 3, events: 2000, percent: 80},
	}
	directions := []Direction{DirectionOut, DirectionIn, DirectionBoth}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			for seed := range shape.cases {
				r := rand.New(rand.NewPCG(uint64(seed), uint64(shape.events)))
				s := history(r, shape.accounts, shape.events, shape.percent)
				limits := FlowLimits{Direction: directions[seed%3], MaxDepth: 1 + r.IntN(3), MaxEdges: MaxFlowEdges}
				if r.IntN(4) == 0 {
					limits.MaxEdges = 1 + r.IntN(20)
				}
				if r.IntN(3) == 0 {
					limits.FromBlock = uint64(r.IntN(int(s.height)))
					limits.ToBlock = limits.FromBlock + uint64(r.IntN(int(s.height))) // may pass the height
				}
				root := addr(0)
				if r.IntN(10) == 0 {
					root = common.Address{}
				}
				for _, queried := range []bool{false, true} {
					var store Store = s.fakeStore
					if queried {
						store = s
					}
					got := flow(t, store, root, limits)
					want := s.modelFlow(root, limits, queried)
					require.Equal(t, want, asModel(got), fmt.Sprintf("seed %d queried %t %+v", seed, queried, limits))
				}
			}
		})
	}
}
