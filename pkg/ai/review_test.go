package ai

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/query"
)

// stores are the fake's two ways of being read.
func stores(s *relationalFake) map[string]Store {
	return map[string]Store{"listed": s.fakeStore, "queried": s}
}

// nth times out the queries of root whose number is in which, from 1.
func nth(root string, which ...int) func(query.Spec) bool {
	n := 0
	return func(spec query.Spec) bool {
		if spec.Root != root {
			return false
		}
		n++
		return slices.Contains(which, n)
	}
}

func queries(s *relationalFake, root string) int {
	n := 0
	for _, spec := range s.specs {
		if spec.Root == root {
			n++
		}
	}
	return n
}

// A kind with edges in the answer is available, partial when a read of it
// timed out.
func TestFundFlowPartialKinds(t *testing.T) {
	complete := []SectionState{{Name: SectionNative, Available: true}, {Name: SectionTransfers, Available: true}}
	t.Run("the root's native query", func(t *testing.T) {
		s := relational()
		s.transfer(addr(900), addr(0), addr(1), 1)
		s.send(addr(1), addr(2), 5)
		s.timeout = nth(tableAddressList, 1)
		got := flow(t, s, addr(0), FlowLimits{})
		assert.Equal(t, []string{"0>1 1 token 900", "1>2 5"}, edges(got))
		assert.Equal(t, SectionState{Name: SectionNative, Available: true, Reason: ReasonTimeout}, got.Sections[0])
		assert.Len(t, got.Windows, 2)
		assert.Equal(t, 1, left(got)[OmittedTimeout].Nodes)
	})
	t.Run("one side of both", func(t *testing.T) {
		s := relational()
		s.transfer(addr(900), addr(0), addr(1), 1)
		s.transfer(addr(900), addr(2), addr(0), 1)
		s.timeout = nth(tableERC20, 2)
		got := flow(t, s, addr(0), FlowLimits{Direction: DirectionBoth, MaxDepth: 1})
		assert.Equal(t, []string{"0>1 1 token 900"}, edges(got))
		assert.Equal(t, SectionState{Name: SectionTransfers, Available: true, Reason: ReasonTimeout}, got.Sections[1])
		assert.Len(t, got.Windows, 2)
	})
	t.Run("the list of the sender", func(t *testing.T) {
		s := relational()
		s.transfer(addr(900), addr(0), addr(0), 7)
		s.timeout = nth(tableERC20, 1)
		got := flow(t, s, addr(0), FlowLimits{Direction: DirectionBoth, MaxDepth: 1})
		assert.Equal(t, []string{"0>0 7 token 900"}, edges(got), "a self transfer is still in the other list")
	})
	t.Run("one timeout, then on", func(t *testing.T) {
		s := relational()
		for i := 1; i <= 5; i++ {
			s.transfer(addr(900), addr(0), addr(i), 1)
			s.transfer(addr(900), addr(i), addr(10+i), 1)
		}
		s.timeout = nth(tableERC20, 2)
		got := flow(t, s, addr(0), FlowLimits{MaxDepth: 2})
		assert.Len(t, got.Edges, 9)
		assert.Equal(t, 6, queries(s, tableERC20))
		assert.Equal(t, 1, left(got)[OmittedTimeout].Nodes)
	})
	t.Run("two timeouts end a kind", func(t *testing.T) {
		s := relational()
		for i := 1; i <= 5; i++ {
			s.transfer(addr(900), addr(0), addr(i), 1)
			s.send(addr(i), addr(10+i), 1)
			s.transfer(addr(900), addr(i), addr(10+i), 1)
		}
		s.timeout = nth(tableERC20, 2, 3)
		got := flow(t, s, addr(0), FlowLimits{MaxDepth: 2})
		assert.Equal(t, 3, queries(s, tableERC20))
		assert.Equal(t, 5, left(got)[OmittedTimeout].Nodes)
		assert.Equal(t, 6, queries(s, tableAddressList), "the other kind goes on")
		assert.Equal(t, SectionState{Name: SectionTransfers, Available: true, Reason: ReasonTimeout}, got.Sections[1])
	})
	t.Run("nothing of a kind", func(t *testing.T) {
		s := relational()
		s.send(addr(0), addr(1), 1)
		s.timeout = func(spec query.Spec) bool { return spec.Root == tableERC20 }
		got := flow(t, s, addr(0), FlowLimits{})
		assert.Equal(t, SectionState{Name: SectionTransfers, Reason: ReasonTimeout}, got.Sections[1])
		assert.Len(t, got.Windows, 1)
		assert.Equal(t, complete[0], got.Sections[0])
	})
}

func TestContractCreationValue(t *testing.T) {
	deployer, contract, user := addr(0), addr(1), addr(2)
	s := relational()
	s.create(deployer, contract, 5, true)
	s.send(contract, user, 3)
	for name, store := range stores(s) {
		assert.Equal(t, []string{"0>1 5"}, edges(flow(t, store, contract, FlowLimits{Direction: DirectionIn, MaxDepth: 1})), name)
		assert.Equal(t, []string{"1>2 3", "0>1 5"}, edges(flow(t, store, user, FlowLimits{Direction: DirectionIn})), "deeper, %s", name)
		assert.Equal(t, []string{"0>1 5", "1>2 3"}, edges(flow(t, store, contract, FlowLimits{Direction: DirectionBoth, MaxDepth: 1})), name)
		assert.Equal(t, []string{"0>1 5", "1>2 3"}, edges(flow(t, store, deployer, FlowLimits{})), name)
		assert.Empty(t, edges(flow(t, store, contract, FlowLimits{Direction: DirectionIn, FromBlock: 2})), "created before the range, %s", name)

		got := dossier(t, store, Options{}, AddressSubject(contract), MaxBudget)
		activity := items(got, ItemActivity)[0].Activity
		assert.True(t, activity.IncludesCreation, name)
		assert.Equal(t, 1, activity.Window.Transactions, name)
		assert.Equal(t, 1, activity.Received, name)
		assert.Equal(t, Amount("5"), activity.ValueReceived, name)
		recent := items(got, ItemRecent)
		require.Len(t, recent, 2, name)
		assert.Equal(t, FlagReceived, recent[1].Recent.Flag, name)
	}

	failed := relational()
	tx := failed.create(deployer, contract, 5, false)
	for name, store := range stores(failed) {
		assert.Empty(t, edges(flow(t, store, deployer, FlowLimits{})), name)
		got := dossier(t, store, Options{}, TransactionSubject(tx.Hash), MaxBudget)
		assert.Nil(t, items(got, ItemTransaction)[0].Transaction.Created, name)
		assert.Empty(t, items(got, ItemTransaction)[0].Transaction.Selector, "init code is no selector")
		got = dossier(t, store, Options{}, AddressSubject(deployer), MaxBudget)
		assert.Zero(t, items(got, ItemActivity)[0].Activity.Counterparties, name)
		assert.Nil(t, items(got, ItemRecent)[0].Recent.Counterparty, name)
	}
}

func TestFundFlowDoesNotExpandTheZeroAddress(t *testing.T) {
	s := relational()
	var zero common.Address
	s.transfer(addr(900), addr(0), zero, 5)
	s.transfer(addr(900), zero, addr(1), 6)
	for name, store := range stores(s) {
		got := flow(t, store, addr(0), FlowLimits{})
		require.Len(t, got.Edges, 1, name)
		assert.Len(t, got.Nodes, 2, name)
		assert.Len(t, flow(t, store, zero, FlowLimits{}).Edges, 1, "as the root it is, %s", name)
	}
}

func TestRequestDeadline(t *testing.T) {
	slow := func(call string) func(string) error {
		return func(name string) error {
			if name == call {
				time.Sleep(60 * time.Millisecond)
			}
			return nil
		}
	}
	for name, call := range map[string]string{"listed": "index", "queried": "query"} {
		for _, deaf := range []bool{false, true} {
			s := relational()
			s.send(addr(0), addr(1), 5)
			s.onCall, s.deaf = slow(call), deaf
			store := stores(s)[name]
			f := newFacade(t, store, Options{Timeout: 20 * time.Millisecond})
			flowed, err := f.FundFlow(context.Background(), addr(0), FlowLimits{})
			assert.ErrorIs(t, err, ErrDeadline, "%s deaf %t", name, deaf)
			assert.ErrorIs(t, err, context.DeadlineExceeded)
			assert.Nil(t, flowed)
			// A dossier queries the token transfers and reads the index.
			got, err := f.Dossier(context.Background(), AddressSubject(addr(0)), MaxBudget)
			assert.ErrorIs(t, err, ErrDeadline, "%s deaf %t", name, deaf)
			assert.Nil(t, got)

			// The caller's own deadline is not the facade's.
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			_, err = newFacade(t, store, Options{}).FundFlow(ctx, addr(0), FlowLimits{})
			cancel()
			if !deaf {
				assert.ErrorIs(t, err, context.DeadlineExceeded)
				assert.NotErrorIs(t, err, ErrDeadline)
			}
		}
	}
	_, err := New(newFake(), Options{Timeout: -1})
	assert.ErrorIs(t, err, ErrInvalidRequest)
}

func TestZeroTransfersTakeNoPlaceOfTheWindow(t *testing.T) {
	s := relational()
	for range 60 {
		s.transfer(addr(900), addr(0), addr(1), 0)
	}
	s.transfer(addr(900), addr(0), addr(2), 3)
	for name, store := range stores(s) {
		got := flow(t, store, addr(0), FlowLimits{})
		assert.Equal(t, []string{"0>2 3 token 900"}, edges(got), name)
		assert.NotContains(t, left(got), OmittedReads, name)
	}
	listed := dossier(t, s.fakeStore, Options{}, AddressSubject(addr(0)), MaxBudget)
	assert.Empty(t, items(listed, ItemToken), "none of the window moved anything")

	// The port cannot filter, and stops at its scan.
	s = relational()
	for range flowTransferScan + 10 {
		s.transfer(addr(900), addr(0), addr(1), 0)
	}
	s.transfer(addr(900), addr(0), addr(2), 3)
	got := flow(t, s.fakeStore, addr(0), FlowLimits{})
	assert.Empty(t, got.Edges)
	assert.Equal(t, 1, left(got)[OmittedReads].Nodes)
	assert.Equal(t, []string{"0>2 3 token 900"}, edges(flow(t, s, addr(0), FlowLimits{})))
}

// reader returns its findings whatever it is asked.
type reader []anomaly.Finding

func (r reader) RecentAnomalies(context.Context, anomaly.Subject, uint64, int) ([]anomaly.Finding, error) {
	return r, nil
}

func TestAnswersKeepToTheirHeight(t *testing.T) {
	s := newFake()
	s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(1), 5)
	s.height = 2
	subject := anomaly.AddressSubject(addr(0))
	findings := reader{finding(t, subject, 1, "a"), finding(t, subject, 3, "future"), finding(t, subject, 2, "b"), finding(t, subject, 2, "a")}
	got := dossier(t, s, Options{Anomalies: findings}, AddressSubject(addr(0)), MaxBudget)
	var blocks []uint64
	var ids []string
	for _, item := range items(got, ItemAnomaly) {
		blocks, ids = append(blocks, item.Anomaly.Block), append(ids, string(item.Anomaly.ID))
	}
	assert.Equal(t, []uint64{2, 2, 1}, blocks)
	assert.Less(t, ids[0], ids[1], "one block's by id")

	// A record of a later block is not of the answer, nor is a verification
	// that did not succeed.
	s.created[addr(0)] = &port.ContractCreation{ContractAddress: addr(0), TransactionHash: hashOf(3), BlockNumber: 3}
	s.verified[addr(0)] = &port.ContractVerification{Address: addr(0), Name: "no"}
	got = dossier(t, s, Options{}, AddressSubject(addr(0)), MaxBudget)
	assert.Equal(t, SectionState{Name: SectionContract, Reason: ReasonNotRecorded}, section(t, got, SectionContract))
	assert.Len(t, items(got, ItemRecent), 2)

	f := newFacade(t, s, Options{})
	_, err := f.FundFlow(context.Background(), addr(0), FlowLimits{FromBlock: 3})
	assert.ErrorIs(t, err, ErrInvalidRequest)
	assert.Equal(t, uint64(2), flow(t, s, addr(0), FlowLimits{FromBlock: 2, ToBlock: 9}).ToBlock)

	var noStore *fakeStore
	_, err = New(noStore, Options{})
	assert.ErrorIs(t, err, ErrInvalidRequest)
	var noReader *fakeAnomalies
	_, err = New(s, Options{Anomalies: noReader})
	assert.ErrorIs(t, err, ErrInvalidRequest)
}

// A contract's long names are cut, so its token leaves room for the others.
func TestDossierCutsNames(t *testing.T) {
	s := newFake()
	long := strings.Repeat("<", 4000)
	for i := range maxTokens {
		token := addr(900 + i)
		s.send(addr(0), addr(1), 1, transferLog(token, addr(0), addr(1), 1))
		s.tokens[token] = &port.TokenMetadata{Address: token, Standard: port.TokenStandardERC721, Name: long, Symbol: long, Decimals: 18}
	}
	s.verified[addr(0)] = &port.ContractVerification{Address: addr(0), IsVerified: true, Name: long}
	got := dossier(t, s, Options{}, AddressSubject(addr(0)), MaxBudget)
	tokens := items(got, ItemToken)
	require.Len(t, tokens, maxTokens, "every token fits")
	assert.LessOrEqual(t, len(tokens[0].Token.Name.text()), 128)
	assert.True(t, tokens[0].Token.Name.truncated)
	assert.LessOrEqual(t, len(tokens[0].Token.Symbol.text()), 64)
	assert.LessOrEqual(t, len(items(got, ItemContract)[0].Contract.Name.text()), 128)
	assert.Nil(t, tokens[0].Token.Decimals, "only an ERC-20 token has decimals")
}

func TestDossierTokenCounts(t *testing.T) {
	a, token := addr(0), addr(900)
	s := relational()
	s.send(a, addr(1), 1, transferLog(token, a, addr(1), 3), transferLog(token, addr(2), addr(3), 100))
	s.transfer(token, a, addr(1), 3)
	got := dossier(t, s.fakeStore, Options{}, AddressSubject(a), MaxBudget)
	assert.Equal(t, &Token{Address: token, Transfers: 1, In: "0", Out: "3"}, items(got, ItemToken)[0].Token,
		"the transfer between others is not the account's")

	// The ERC-20 lists were summed when the ERC-721 query timed out: the
	// receipts are counted alone.
	s.timeout = func(spec query.Spec) bool { return spec.Root == tableERC721 }
	got = dossier(t, s, Options{}, AddressSubject(a), MaxBudget)
	assert.Equal(t, &Token{Address: token, Transfers: 1, In: "0", Out: "3"}, items(got, ItemToken)[0].Token)

	s.timeout = nil
	s.states["token.transfers"] = port.FeatureState{}
	got = dossier(t, s, Options{}, AddressSubject(a), MaxBudget)
	assert.Equal(t, SourceReceipts, section(t, got, SectionTokens).Source)
	flowed := flow(t, s, a, FlowLimits{})
	assert.Equal(t, SectionState{Name: SectionTransfers, Reason: ReasonIncomplete}, flowed.Sections[1])
}

func TestMissingReceipts(t *testing.T) {
	s := relational()
	tx := s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(2), 6)
	delete(s.receipts, tx.Hash)

	got := flow(t, s.fakeStore, addr(0), FlowLimits{MaxDepth: 1})
	assert.Equal(t, []string{"0>2 6"}, edges(got), "value without a receipt is not known to have moved")
	assert.Equal(t, 1, left(got)[OmittedMissing].Nodes)
	of := dossier(t, s.fakeStore, Options{}, AddressSubject(addr(0)), MaxBudget)
	assert.Equal(t, 1, section(t, of, SectionActivity).Omitted)
	assert.Equal(t, Amount("6"), items(of, ItemActivity)[0].Activity.ValueSent)
}

// The query already filtered on success: receipts are read only where the
// created address is wanted.
func TestQueriedFlowReadsFewReceipts(t *testing.T) {
	s := relational()
	s.send(addr(0), addr(1), 5)
	s.send(addr(1), addr(2), 5)
	calls := map[string]int{}
	s.onCall = func(name string) error { calls[name]++; return nil }
	assert.Len(t, flow(t, s, addr(0), FlowLimits{}).Edges, 2)
	assert.Zero(t, calls["receipts"])
}

func TestDossierRecentIsNewestFirstWithACreation(t *testing.T) {
	contract := addr(1)
	s := newFake()
	s.send(addr(2), contract, 1)
	s.create(addr(0), contract, 5, true)
	s.send(contract, addr(2), 1)
	s.send(addr(2), contract, 1)
	var blocks []uint64
	for _, item := range items(dossier(t, s, Options{}, AddressSubject(contract), MaxBudget), ItemRecent) {
		blocks = append(blocks, item.Recent.Block)
	}
	assert.Equal(t, []uint64{4, 3, 2, 1}, blocks)
}

func TestStoreDeadlineKeepsItsCause(t *testing.T) {
	cause := errors.New("connection lost")
	s := newFake()
	s.send(addr(0), addr(1), 5)

	// A deadline of the store's own, long before the facade's limit.
	s.onCall = func(string) error { return fmt.Errorf("%w: %w", cause, context.DeadlineExceeded) }
	_, err := newFacade(t, s, Options{}).FundFlow(context.Background(), addr(0), FlowLimits{})
	assert.ErrorIs(t, err, cause)
	assert.NotErrorIs(t, err, ErrDeadline)

	// Past the limit, also when the caller's deadline is later than it.
	s.onCall = func(string) error {
		time.Sleep(60 * time.Millisecond)
		return cause
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	_, err = newFacade(t, s, Options{Timeout: 20 * time.Millisecond}).FundFlow(ctx, addr(0), FlowLimits{})
	assert.ErrorIs(t, err, ErrDeadline)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.ErrorIs(t, err, cause)
}

func TestPortTokenWindowWithoutANextPage(t *testing.T) {
	s := newFake()
	for range flowTransferWindow + 10 {
		s.transfer(addr(900), addr(0), addr(1), 1)
	}
	got := flow(t, s, addr(0), FlowLimits{MaxDepth: 1})
	require.Len(t, got.Edges, 1)
	assert.Equal(t, flowTransferWindow, got.Edges[0].Transfers)
	assert.Equal(t, 1, left(got)[OmittedReads].Nodes)
}

func TestDossierReceiptTokensSkipZeroAmounts(t *testing.T) {
	s := newFake()
	s.send(addr(0), addr(1), 1, transferLog(addr(900), addr(0), addr(1), 0))
	got := dossier(t, s, Options{}, AddressSubject(addr(0)), MaxBudget)
	assert.Equal(t, SourceReceipts, section(t, got, SectionTokens).Source)
	assert.Empty(t, items(got, ItemToken))
}

func TestMissingTransactionRecords(t *testing.T) {
	s := newFake()
	tx := s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(2), 6)
	delete(s.txs, tx.Hash)
	got := flow(t, s, addr(0), FlowLimits{MaxDepth: 1})
	assert.Equal(t, []string{"0>2 6"}, edges(got))
	assert.Equal(t, 1, left(got)[OmittedMissing].Nodes)
	of := dossier(t, s, Options{}, AddressSubject(addr(0)), MaxBudget)
	assert.Equal(t, 1, section(t, of, SectionActivity).Omitted)
}

func TestNativeSpecRangeBounds(t *testing.T) {
	filters := func(from, to uint64) (out []string) {
		for _, f := range nativeSpec(addr(0), DirectionBoth, from, to, 10).Filters {
			if f.Column.Column == columnBlock {
				out = append(out, string(f.Op))
			}
		}
		return out
	}
	assert.Empty(t, filters(0, 10))
	assert.Equal(t, []string{string(query.OpAtLeast)}, filters(1, 10))
	assert.Equal(t, []string{string(query.OpAtMost)}, filters(0, 9))
}
