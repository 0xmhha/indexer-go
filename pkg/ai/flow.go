package ai

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The limits of a fund flow. A request for more is cut to them.
const (
	MaxFlowDepth = 3
	MaxFlowEdges = 100
)

// The read limits of a fund flow.
const (
	flowTransactionWindow = 50
	flowTransferWindow    = 50
	// flowTransferScan is the transfers of one list read through the port to
	// fill the window, since the port cannot filter out amounts of zero: the
	// most that one page of the stores holds.
	flowTransferScan = 2 * flowTransferWindow
	// maxFlowTimeouts is the queries of one kind of edge that may time out
	// before no more of them are sent.
	maxFlowTimeouts = 2
	// maxFlowNodesRead is the nodes whose history is read; the others are
	// only listed.
	maxFlowNodesRead = 32
	// callsPerFlowNode is the index, the creation record, the transactions
	// and receipts and the two token lists. maxFlowRows bounds the records
	// all nodes return; a receipt carries all its logs, so it is no bound on
	// bytes.
	callsPerFlowNode = 6
	maxFlowRows      = maxFlowNodesRead*(3*(flowTransactionWindow+1)+2*flowTransferScan) + 2
)

type (
	// Direction is which way a fund flow follows the money from its root.
	Direction string
	// AssetKind says whether an edge moves the native coin or a token.
	AssetKind string
	// Omission says why something is missing from a fund flow.
	Omission string
	// WindowEnd says which end of a history a read window is at.
	WindowEnd string
)

// The directions.
const (
	DirectionOut  Direction = "out"
	DirectionIn   Direction = "in"
	DirectionBoth Direction = "both"
)

// The kinds of asset.
const (
	AssetNative AssetKind = "native"
	AssetToken  AssetKind = "token"
)

// The ends of a history.
const (
	WindowNewest WindowEnd = "newest"
	WindowOldest WindowEnd = "oldest"
)

// EdgeWindow says how the edges of one kind were read from each node.
type EdgeWindow struct {
	Edges AssetKind `json:"edges"`
	// End is the end of a node's history the window is at.
	End WindowEnd `json:"end"`
	// Limit is the entries taken, each way for token transfers. With
	// RangeMovesWindow they are entries that fit the question (in the range,
	// with a value, and for native value successful and on the followed
	// side). Otherwise they are the entries of the history; token transfers
	// of zero are not counted among them, within a bounded scan.
	Limit int `json:"limit"`
	// RangeMovesWindow says that the window is taken inside the block range.
	// Otherwise it is taken from the whole history and the range only filters
	// it, so a range can hold transfers that are not read.
	RangeMovesWindow bool `json:"range_moves_window"`
}

// The reasons something is left out.
const (
	// OmittedDepth is nodes at the last depth whose edges were not read.
	OmittedDepth Omission = "depth"
	// OmittedEdges is edges past the edge limit, and nodes not read because
	// the graph was full.
	OmittedEdges Omission = "edges"
	// OmittedReads is history past a read window, and nodes past the number
	// of nodes that are read.
	OmittedReads Omission = "reads"
	// OmittedMissing is nodes with an indexed transaction whose record or
	// receipt the store does not have. Only the port path finds them: a
	// query leaves such a transaction out.
	OmittedMissing Omission = "missing_records"
	// OmittedTimeout is nodes with a query that timed out, or that was not
	// sent after too many did.
	OmittedTimeout Omission = "query_timeout"
	// OmittedSize is edges cut so that the answer fits a size, the deepest
	// first, and the nodes no other edge reaches (Flow.Fit).
	OmittedSize Omission = "answer_size"
)

// FlowLimits bounds a fund flow. The zero value follows outgoing transfers
// over the whole indexed range at the largest depth and edge count.
type FlowLimits struct {
	Direction Direction
	// MaxDepth and MaxEdges of zero or above the limit are the limit; a
	// negative one is refused.
	MaxDepth int
	MaxEdges int
	// FromBlock and ToBlock keep the transfers of this range; a ToBlock of
	// zero is the answer's height. Whether the range also moves the read
	// windows is in Flow.Windows.
	FromBlock uint64
	ToBlock   uint64
}

// Node is an account of a fund flow; Depth is its distance from the root.
type Node struct {
	Address common.Address `json:"address"`
	Depth   int            `json:"depth"`
}

// Edge is what From moved to To of one asset, summed over the transfers that
// one node's read window holds: of the two ends, the one with more of them.
type Edge struct {
	From       common.Address  `json:"from"`
	To         common.Address  `json:"to"`
	Asset      AssetKind       `json:"asset"`
	Token      *common.Address `json:"token,omitempty"`
	Amount     Amount          `json:"amount"`
	Transfers  int             `json:"transfers"`
	FirstBlock uint64          `json:"first_block"`
	LastBlock  uint64          `json:"last_block"`
	Depth      int             `json:"depth"`
	// Partial says that the history the sum was taken from goes on past the
	// window, so more may have moved.
	Partial bool `json:"partial,omitempty"`
}

// Left counts what one reason left out. A count of zero with a reason means
// that something is left out and how much is not known.
type Left struct {
	Reason Omission `json:"reason"`
	Edges  int      `json:"edges,omitempty"`
	Nodes  int      `json:"nodes,omitempty"`
}

// Flow is the answer of a fund flow: nodes by depth and address, edges by
// depth, sender, recipient and token.
type Flow struct {
	Root      common.Address `json:"root"`
	Direction Direction      `json:"direction"`
	Height    uint64         `json:"height"`
	Snapshot  bool           `json:"snapshot"`
	FromBlock uint64         `json:"from_block"`
	ToBlock   uint64         `json:"to_block"`
	MaxDepth  int            `json:"max_depth"`
	MaxEdges  int            `json:"max_edges"`
	// Windows says how each available kind of edge was read.
	Windows   []EdgeWindow   `json:"windows"`
	Sections  []SectionState `json:"sections"`
	Nodes     []Node         `json:"nodes"`
	Edges     []Edge         `json:"edges"`
	Truncated bool           `json:"truncated"`
	Left      []Left         `json:"left_out"`
}

// FundFlow follows what the root moved, or received, hop by hop: successful
// transactions with a native value, the value a contract received at its
// creation, and ERC-20 transfers. A store that is a
// port.RelationalReader gives the newest of them inside the block range;
// another gives the newest indexed transactions and the oldest token
// transfers of the whole history, and Flow.Windows says so. Value moved inside
// a call and single tokens (ERC-721) are not edges. Nodes are read breadth
// first, each once, in address order; of the edges one node gives, those with
// the latest block are taken first. An edge found again by another node is
// not added to, so a cycle ends. The zero address is listed, and expanded
// only as the root: what is minted or burned is not followed through it.
//
// A kind of edge is unavailable only when none of its reads answered; when
// some timed out it is available with ReasonTimeout. A FromBlock above the
// answer's height is refused; a ToBlock above it is the height.
func (f *Facade) FundFlow(ctx context.Context, root common.Address, limits FlowLimits) (*Flow, error) {
	switch limits.Direction {
	case "":
		limits.Direction = DirectionOut
	case DirectionOut, DirectionIn, DirectionBoth:
	default:
		return nil, fmt.Errorf("%w: unknown direction", ErrInvalidRequest)
	}
	if limits.MaxDepth < 0 || limits.MaxEdges < 0 {
		return nil, fmt.Errorf("%w: negative limit", ErrInvalidRequest)
	}
	if limits.ToBlock != 0 && limits.FromBlock > limits.ToBlock {
		return nil, fmt.Errorf("%w: block range %d to %d", ErrInvalidRequest, limits.FromBlock, limits.ToBlock)
	}
	if limits.MaxDepth == 0 || limits.MaxDepth > MaxFlowDepth {
		limits.MaxDepth = MaxFlowDepth
	}
	if limits.MaxEdges == 0 || limits.MaxEdges > MaxFlowEdges {
		limits.MaxEdges = MaxFlowEdges
	}

	var out *Flow
	err := f.read(ctx, func(ctx context.Context, v view) error {
		if limits.FromBlock > v.height {
			return fmt.Errorf("%w: block %d is above the latest, %d", ErrInvalidRequest, limits.FromBlock, v.height)
		}
		if limits.ToBlock == 0 || limits.ToBlock > v.height {
			limits.ToBlock = v.height
		}
		walk := &walk{f: f, height: v.height, limits: limits}
		flow := &Flow{Root: root, Direction: limits.Direction, Height: v.height, Snapshot: v.snapshot,
			FromBlock: limits.FromBlock, ToBlock: limits.ToBlock, MaxDepth: limits.MaxDepth, MaxEdges: limits.MaxEdges}
		if err := walk.sources(ctx, flow); err != nil {
			return err
		}
		if err := walk.run(ctx, flow); err != nil {
			return err
		}
		out = flow
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Fit cuts edges from the end of the list, so from the greatest depth, until
// the flow encodes to at most maxBytes, drops the nodes no kept edge
// reaches and counts both under OmittedSize. The same flow is cut the same
// way. A flow that fits is not changed; one too large without any edge is
// left with none.
func (f *Flow) Fit(maxBytes int) error {
	data, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("encode the fund flow: %w", err)
	}
	if len(data) <= maxBytes {
		return nil
	}
	whole := *f
	// fits keeps the longest prefix known to fit, or none.
	low, high := 0, len(whole.Edges)-1
	for low < high {
		middle := (low + high + 1) / 2
		data, err := json.Marshal(whole.cut(middle))
		if err != nil {
			return fmt.Errorf("encode the fund flow: %w", err)
		}
		if len(data) <= maxBytes {
			low = middle
		} else {
			high = middle - 1
		}
	}
	*f = whole.cut(low)
	return nil
}

// cut is f with its first edges only.
func (f Flow) cut(edges int) Flow {
	edges = max(min(edges, len(f.Edges)), 0)
	reached := map[common.Address]bool{f.Root: true}
	for _, e := range f.Edges[:edges] {
		reached[e.From], reached[e.To] = true, true
	}
	nodes := make([]Node, 0, len(f.Nodes))
	for _, n := range f.Nodes {
		if reached[n.Address] {
			nodes = append(nodes, n)
		}
	}
	left := Left{Reason: OmittedSize, Edges: len(f.Edges) - edges, Nodes: len(f.Nodes) - len(nodes)}
	f.Edges, f.Nodes = f.Edges[:edges], nodes
	f.Left = append(slices.Clone(f.Left), left)
	f.Truncated = true
	return f
}

type walk struct {
	f      *Facade
	height uint64
	limits FlowLimits
	// native and tokens are nil when the kind cannot be read.
	native, tokens *edgeKind
	// index and transfers are the ports read without a relational reader.
	index      port.AddressTransactionsNewestFirst
	transfers  transferReader
	relational port.RelationalReader
}

// edgeKind is the reading of one kind of edge over a walk.
type edgeKind struct {
	section  SectionName
	asset    AssetKind
	timeouts int
	// answered says that a read of the kind returned.
	answered bool
}

// attempt runs one query of the kind, unless too many timed out, and reports
// whether it answered. The storage is healthy when a query times out: the
// answer goes on without it and says so, since failing would leave a busy
// account without any answer.
func (k *edgeKind) attempt(out *nodeRead, query func() error) (bool, error) {
	if k.timeouts < maxFlowTimeouts {
		err := query()
		if err == nil {
			k.answered = true
			return true, nil
		}
		if !errors.Is(err, port.ErrQueryTimeout) {
			return false, err
		}
		k.timeouts++
	}
	out.timedOut = true
	return false, nil
}

// sources finds what edges can be read from and says so in the flow.
func (w *walk) sources(ctx context.Context, flow *Flow) error {
	states, err := w.f.features(ctx)
	if err != nil {
		return err
	}
	w.relational, _ = w.f.store.(port.RelationalReader)
	flow.Windows = []EdgeWindow{}
	open := func(name SectionName, asset AssetKind, supported bool, feature string, window EdgeWindow) *edgeKind {
		section := SectionState{Name: name}
		var kind *edgeKind
		switch {
		case !supported:
			section.Reason = ReasonNotSupported
		case !states[feature].Complete():
			section.Reason = ReasonIncomplete
		default:
			section.Available = true
			window.Edges = asset
			if w.relational != nil {
				window.End, window.RangeMovesWindow = WindowNewest, true
			}
			flow.Windows = append(flow.Windows, window)
			kind = &edgeKind{section: name, asset: asset}
		}
		flow.Sections = append(flow.Sections, section)
		return kind
	}
	var indexed, listed bool
	w.index, indexed = w.f.store.(port.AddressTransactionsNewestFirst)
	w.transfers, listed = w.f.store.(transferReader)
	w.native = open(SectionNative, AssetNative, indexed || w.relational != nil, featureAddressIndex,
		EdgeWindow{End: WindowNewest, Limit: flowTransactionWindow})
	w.tokens = open(SectionTransfers, AssetToken, listed || w.relational != nil, featureTokenTransfers,
		EdgeWindow{End: WindowOldest, Limit: flowTransferWindow})
	return nil
}

// settle marks the kinds that had timeouts: unavailable when nothing of the
// kind was read, and partial otherwise.
func (w *walk) settle(flow *Flow) {
	for _, kind := range []*edgeKind{w.native, w.tokens} {
		if kind == nil || kind.timeouts == 0 {
			continue
		}
		for i := range flow.Sections {
			if flow.Sections[i].Name == kind.section {
				flow.Sections[i].Available, flow.Sections[i].Reason = kind.answered, ReasonTimeout
			}
		}
		if !kind.answered {
			flow.Windows = slices.DeleteFunc(flow.Windows, func(e EdgeWindow) bool { return e.Edges == kind.asset })
		}
	}
}

type edgeKey struct {
	from, to, token common.Address
	asset           AssetKind
}

func (k edgeKey) compare(o edgeKey) int {
	return cmp.Or(bytes.Compare(k.from[:], o.from[:]), bytes.Compare(k.to[:], o.to[:]),
		cmp.Compare(k.asset, o.asset), bytes.Compare(k.token[:], o.token[:]))
}

type edgeSum struct {
	key         edgeKey
	amount      big.Int
	transfers   int
	first, last uint64
	partial     bool
}

// nodeRead is what one node's history gives.
type nodeRead struct {
	sums map[edgeKey]*edgeSum
	// more, missing and timedOut say why the node's history is not all here.
	more, missing, timedOut bool
}

// graph is a flow being walked.
type graph struct {
	flow   *Flow
	max    int
	depths map[common.Address]int
	edges  map[edgeKey]int // the place of an edge in flow.Edges
	full   Left
}

// add puts in the edges node gave at a depth, the latest first, and returns
// the accounts they reach for the first time.
func (g *graph) add(node common.Address, found nodeRead, depth int) []common.Address {
	sums := make([]*edgeSum, 0, len(found.sums))
	for _, sum := range found.sums {
		sums = append(sums, sum)
	}
	slices.SortFunc(sums, func(a, b *edgeSum) int {
		return cmp.Or(cmp.Compare(b.last, a.last), a.key.compare(b.key))
	})
	var reached []common.Address
	for _, sum := range sums {
		k := sum.key
		if i, known := g.edges[k]; known {
			// The other end of an edge saw it too: the fuller sum stays.
			old := g.flow.Edges[i]
			if sum.transfers > old.Transfers || sum.transfers == old.Transfers && old.Partial && !sum.partial {
				g.flow.Edges[i] = sum.edge(old.Depth)
			}
			continue
		}
		if len(g.flow.Edges) == g.max {
			g.full.Edges++
			continue
		}
		g.edges[k] = len(g.flow.Edges)
		g.flow.Edges = append(g.flow.Edges, sum.edge(depth))
		other := k.to
		if other == node {
			other = k.from
		}
		if _, known := g.depths[other]; !known {
			g.depths[other] = depth
			// The zero address is everyone's counterparty in mints and burns.
			if other != (common.Address{}) {
				reached = append(reached, other)
			}
		}
	}
	return reached
}

func (w *walk) run(ctx context.Context, flow *Flow) error {
	g := &graph{flow: flow, max: w.limits.MaxEdges, depths: map[common.Address]int{flow.Root: 0}, edges: map[edgeKey]int{}}
	level := []common.Address{flow.Root}
	read := 0
	var reads, missing, timedOut Left
	for depth := 1; depth <= w.limits.MaxDepth && len(level) > 0; depth++ {
		var next []common.Address
		for _, node := range level {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(flow.Edges) == g.max {
				g.full.Nodes++
				continue
			}
			if read == maxFlowNodesRead {
				reads.Nodes++
				continue
			}
			read++
			found, err := w.read(ctx, node)
			if err != nil {
				return err
			}
			if found.more {
				reads.Nodes++
			}
			if found.missing {
				missing.Nodes++
			}
			if found.timedOut {
				timedOut.Nodes++
			}
			next = append(next, g.add(node, found, depth)...)
		}
		slices.SortFunc(next, func(a, b common.Address) int { return bytes.Compare(a[:], b[:]) })
		level = next
	}
	w.settle(flow)

	for address, depth := range g.depths {
		flow.Nodes = append(flow.Nodes, Node{Address: address, Depth: depth})
	}
	slices.SortFunc(flow.Nodes, func(a, b Node) int {
		return cmp.Or(cmp.Compare(a.Depth, b.Depth), bytes.Compare(a.Address[:], b.Address[:]))
	})
	slices.SortFunc(flow.Edges, func(a, b Edge) int {
		return cmp.Or(cmp.Compare(a.Depth, b.Depth), a.key().compare(b.key()))
	})
	if flow.Edges == nil {
		flow.Edges = []Edge{}
	}

	flow.Left = []Left{}
	leave := func(reason Omission, l Left) {
		l.Reason = reason
		if l.Edges > 0 || l.Nodes > 0 {
			flow.Left = append(flow.Left, l)
		}
	}
	// What is left in level was found at the last depth and not read.
	leave(OmittedDepth, Left{Nodes: len(level)})
	leave(OmittedEdges, g.full)
	leave(OmittedReads, reads)
	leave(OmittedMissing, missing)
	leave(OmittedTimeout, timedOut)
	flow.Truncated = len(flow.Left) > 0
	return nil
}

func (s *edgeSum) edge(depth int) Edge {
	e := Edge{From: s.key.from, To: s.key.to, Asset: s.key.asset, Amount: amount(&s.amount),
		Transfers: s.transfers, FirstBlock: s.first, LastBlock: s.last, Depth: depth, Partial: s.partial}
	if s.key.asset == AssetToken {
		token := s.key.token
		e.Token = &token
	}
	return e
}

func (e Edge) key() edgeKey {
	k := edgeKey{from: e.From, to: e.To, asset: e.Asset}
	if e.Token != nil {
		k.token = *e.Token
	}
	return k
}

// read sums what node moved in the read windows, one edge per pair and asset.
func (w *walk) read(ctx context.Context, node common.Address) (nodeRead, error) {
	out := nodeRead{sums: map[edgeKey]*edgeSum{}}
	if w.native != nil {
		if err := w.readNative(ctx, node, &out); err != nil {
			return out, err
		}
	}
	if w.tokens != nil {
		if err := w.readTransfers(ctx, node, &out); err != nil {
			return out, err
		}
	}
	return out, nil
}

// add counts a move of value from or to node if the walk follows it; partial
// says that the window it comes from is not the whole history.
func (w *walk) add(out *nodeRead, node common.Address, k edgeKey, value *big.Int, block uint64, partial bool) {
	if block < w.limits.FromBlock || block > w.limits.ToBlock {
		return
	}
	follows := w.limits.Direction != DirectionIn && k.from == node ||
		w.limits.Direction != DirectionOut && k.to == node
	if !follows || value == nil || value.Sign() <= 0 {
		return
	}
	sum := out.sums[k]
	if sum == nil {
		sum = &edgeSum{key: k, first: block, last: block}
		out.sums[k] = sum
	}
	sum.amount.Add(&sum.amount, value)
	sum.transfers++
	sum.first, sum.last = min(sum.first, block), max(sum.last, block)
	sum.partial = sum.partial || partial
}

// readNative adds the native values of the transactions in node's window and,
// when incoming value is followed, of the one that created node.
func (w *walk) readNative(ctx context.Context, node common.Address, out *nodeRead) error {
	var hashes []common.Hash
	var more bool
	if w.relational == nil {
		var err error
		if hashes, more, err = w.f.listWindow(ctx, w.index, node, flowTransactionWindow); err != nil {
			return err
		}
		w.native.answered = true
	} else {
		spec := nativeSpec(node, w.limits.Direction, w.limits.FromBlock, w.limits.ToBlock, w.height)
		answered, err := w.native.attempt(out, func() (err error) {
			hashes, more, err = queryNative(ctx, w.relational, spec)
			return err
		})
		if !answered {
			return err
		}
	}
	// The address index does not list a contract's creation under it.
	if w.limits.Direction != DirectionOut {
		created, err := w.f.creation(ctx, node, w.limits.ToBlock)
		if err != nil {
			return err
		}
		if created != nil && created.BlockNumber >= w.limits.FromBlock && !slices.Contains(hashes, created.TransactionHash) {
			hashes = append(hashes, created.TransactionHash)
		}
	}
	found, err := w.f.readRecords(ctx, hashes, w.height, w.relational != nil)
	if err != nil {
		return err
	}
	out.more, out.missing = out.more || more, found.missing > 0
	for _, e := range found.txs {
		if to := recipient(e); to != nil && e.succeeded() {
			w.add(out, node, edgeKey{from: e.tx.From, to: *to, asset: AssetNative}, e.tx.Value, e.block, more)
		}
	}
	return nil
}

// readTransfers adds the token transfers node sent, received or both: the
// newest in the block range from a relational store, else the oldest of all.
func (w *walk) readTransfers(ctx context.Context, node common.Address, out *nodeRead) error {
	var sides []bool // whether node is the sender
	if w.limits.Direction != DirectionIn {
		sides = append(sides, true)
	}
	if w.limits.Direction != DirectionOut {
		sides = append(sides, false)
	}
	sentRead := false
	for _, sent := range sides {
		var list []transferRow
		var more bool
		if w.relational == nil {
			var err error
			if list, more, err = w.listTransfers(ctx, node, sent); err != nil {
				return err
			}
			w.tokens.answered = true
		} else {
			spec := transferSpec(tableERC20, "value", node, sent, w.limits.FromBlock, w.limits.ToBlock, flowTransferWindow)
			answered, err := w.tokens.attempt(out, func() (err error) {
				list, more, err = queryTransfers(ctx, w.relational, spec)
				return err
			})
			if err != nil {
				return err
			}
			if !answered {
				continue
			}
		}
		sentRead = sentRead || sent
		out.more = out.more || more
		for _, t := range list {
			// A transfer to itself is in both lists and counts once.
			if !sent && sentRead && t.from == node {
				continue
			}
			w.add(out, node, edgeKey{from: t.from, to: t.to, token: t.token, asset: AssetToken}, t.amount, t.block, more)
		}
	}
	return nil
}

// listTransfers is the oldest window of the token transfer port, which lists
// in ascending order only. Amounts of zero take no place of the window, which
// is filled from at most flowTransferScan transfers.
func (w *walk) listTransfers(ctx context.Context, node common.Address, sent bool) ([]transferRow, bool, error) {
	var list []*port.ERC20Transfer
	var next string
	err := w.f.query(ctx, func(ctx context.Context) (err error) {
		list, next, err = w.transfers.GetERC20TransfersByAddress(ctx, node, sent, port.FirstPage(flowTransferScan))
		return err
	})
	if err != nil {
		return nil, false, fmt.Errorf("read token transfers: %w", err)
	}
	out := make([]transferRow, 0, flowTransferWindow)
	for _, t := range list {
		if t.Value == nil || t.Value.Sign() <= 0 {
			continue
		}
		if len(out) == flowTransferWindow {
			return out, true, nil
		}
		out = append(out, transferRow{token: t.ContractAddress, from: t.From, to: t.To, amount: t.Value, block: t.BlockNumber})
	}
	return out, next != "", nil
}
