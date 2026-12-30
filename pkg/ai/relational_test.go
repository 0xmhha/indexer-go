package ai

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/query"
)

// A block range names where in a long history the flow is read.
func TestFundFlowBlockRangeMovesTheWindow(t *testing.T) {
	s := relational()
	for i := range 400 {
		if i%2 == 0 {
			s.send(addr(0), addr(1+i/100), 1)
		} else {
			s.transfer(addr(900), addr(0), addr(11+i/100), 1)
		}
	}
	got := flow(t, s, addr(0), FlowLimits{MaxDepth: 1, FromBlock: 201, ToBlock: 220})
	assert.Equal(t, []string{"0>3 10", "0>13 10 token 900"}, edges(got))
	assert.NotContains(t, left(got), OmittedReads, "the range holds less than a window")
}

// On a history that fits the windows both reads give the same graph; only
// Flow.Windows differs.
func TestFundFlowIsTheSameOnBothReads(t *testing.T) {
	s := relational()
	token := addr(900)
	s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(1), 7)
	s.send(addr(1), addr(0), 3)
	s.send(addr(1), addr(1), 2)
	s.send(addr(2), addr(0), 11)
	s.send(addr(0), addr(3), 0)
	failed := s.send(addr(0), addr(4), 9)
	s.receipts[failed.Hash].Status = 0
	s.transfer(token, addr(0), addr(2), 100)
	s.transfer(token, addr(2), addr(0), 40)
	s.transfer(token, addr(0), addr(0), 1)

	for _, direction := range []Direction{DirectionOut, DirectionIn, DirectionBoth} {
		for _, limits := range []FlowLimits{{Direction: direction}, {Direction: direction, FromBlock: 2, ToBlock: 8}} {
			listed := flow(t, s.fakeStore, addr(0), limits)
			queried := flow(t, s, addr(0), limits)
			assert.Equal(t, []EdgeWindow{
				{Edges: AssetNative, End: WindowNewest, Limit: flowTransactionWindow},
				{Edges: AssetToken, End: WindowOldest, Limit: flowTransferWindow},
			}, listed.Windows)
			assert.Equal(t, []EdgeWindow{
				{Edges: AssetNative, End: WindowNewest, Limit: flowTransactionWindow, RangeMovesWindow: true},
				{Edges: AssetToken, End: WindowNewest, Limit: flowTransferWindow, RangeMovesWindow: true},
			}, queried.Windows)
			listed.Windows, queried.Windows = nil, nil
			assert.Equal(t, listed, queried, "%+v", limits)
		}
	}
}

// The newest of a long history are read, and each query is bound to the node,
// the range and the order of one index.
func TestFundFlowQueries(t *testing.T) {
	s := relational()
	for i := range 80 {
		s.transfer(addr(900), addr(0), addr(1+i), 1)
	}
	got := flow(t, s, addr(0), FlowLimits{MaxDepth: 1, Direction: DirectionBoth})
	assert.Len(t, got.Edges, flowTransferWindow)
	assert.Equal(t, "0>31 1 token 900", edges(got)[0], "the 30 oldest are past the window")
	assert.Equal(t, 1, left(got)[OmittedReads].Nodes)

	var described []string
	for _, spec := range s.specs {
		described = append(described, describe(spec))
	}
	const transfers = "erc20_transfers by block_number desc, log_index desc, tx_hash desc where "
	const native = "address_transactions by id desc where address eq, status eq"
	const value = ", any:value gte, any:value is_null limit 50"
	assert.Equal(t, []string{
		native + value,
		transfers + "from_addr eq, block_number gte, block_number lte, value gte limit 50",
		transfers + "to_addr eq, block_number gte, block_number lte, value gte limit 50",
	}, described)

	for direction, column := range map[Direction]string{DirectionOut: "from_addr", DirectionIn: "to_addr"} {
		s.specs = nil
		flow(t, s, addr(0), FlowLimits{MaxDepth: 1, Direction: direction})
		assert.Equal(t, native+", "+column+" eq"+value, describe(s.specs[0]))
		assert.Len(t, s.specs, 2)
	}

	// A bound that leaves something out is sent with both kinds of query.
	s.specs = nil
	flow(t, s, addr(0), FlowLimits{MaxDepth: 1, FromBlock: 3, ToBlock: 9})
	assert.Equal(t, native+", block_number gte, block_number lte, from_addr eq"+value, describe(s.specs[0]))
}

// A row whose value column is not filled is not filtered out by it.
func TestFundFlowKeepsRowsWithoutTheValueColumn(t *testing.T) {
	spec := nativeSpec(addr(0), DirectionOut, 0, 10, 10)
	assert.Equal(t, []query.Filter{
		where(tableTxs, "value", query.OpAtLeast, query.Int(1)),
		where(tableTxs, "value", query.OpIsNull),
	}, spec.AnyOf)
}

func TestFundFlowQueryTimeouts(t *testing.T) {
	build := func(timeout func(query.Spec) bool) *relationalFake {
		s := relational()
		for i := 1; i <= 6; i++ {
			s.send(addr(0), addr(i), 1)
			s.transfer(addr(900), addr(0), addr(i), 1)
		}
		s.timeout = timeout
		return s
	}
	s := build(func(spec query.Spec) bool { return spec.Root == tableAddressList })
	got := flow(t, s, addr(0), FlowLimits{})
	assert.Len(t, got.Edges, 6, "the token edges are still answered")
	assert.Equal(t, []SectionState{
		{Name: SectionNative, Reason: ReasonTimeout},
		{Name: SectionTransfers, Available: true},
	}, got.Sections)
	assert.Equal(t, 7, left(got)[OmittedTimeout].Nodes)
	native := 0
	for _, spec := range s.specs {
		if spec.Root == tableAddressList {
			native++
		}
	}
	assert.Equal(t, maxFlowTimeouts, native, "no more queries of a kind after it kept timing out")

	s = build(func(query.Spec) bool { return true })
	got = flow(t, s, addr(0), FlowLimits{})
	assert.Empty(t, got.Edges)
	assert.True(t, got.Truncated)
	assert.Len(t, s.specs, 2, "the root alone: one query of each kind")
}

// Transfers to an account in transactions of others are in the token list
// only when it is read from the transfer tables.
func TestDossierTokensFromTransfers(t *testing.T) {
	a, token := addr(0), addr(900)
	s := relational()
	s.send(a, addr(1), 5, transferLog(addr(901), a, addr(1), 3))
	for range 60 {
		s.transfer(token, addr(2), a, 2)
	}
	s.transfer(token, a, a, 1)

	got := dossier(t, s, Options{}, AddressSubject(a), MaxBudget)
	assert.Equal(t, SectionState{Name: SectionTokens, Available: true, Source: SourceTransfers,
		Limit: dossierTransferWindow, More: true}, section(t, got, SectionTokens))
	tokens := items(got, ItemToken)
	require.Len(t, tokens, 1, "the fake indexes no transfer of the log")
	// The newest 50 received hold the self transfer and 49 of the others.
	assert.Equal(t, &Token{Address: token, Transfers: 50, In: "99", Out: "1"}, tokens[0].Token)
	assert.LessOrEqual(t, s.rows, maxDossierRows)
	assert.LessOrEqual(t, s.calls, maxDossierCalls)

	listed := dossier(t, s.fakeStore, Options{}, AddressSubject(a), MaxBudget)
	assert.Equal(t, SourceReceipts, section(t, listed, SectionTokens).Source)
	assert.Equal(t, addr(901), items(listed, ItemToken)[0].Token.Address)

	s.timeout = func(query.Spec) bool { return true }
	got = dossier(t, s, Options{}, AddressSubject(a), MaxBudget)
	assert.Equal(t, SectionState{Name: SectionTokens, Available: true, Reason: ReasonTimeout, Source: SourceReceipts,
		Limit: activityWindow}, section(t, got, SectionTokens))
	assert.Equal(t, addr(901), items(got, ItemToken)[0].Token.Address)
}
