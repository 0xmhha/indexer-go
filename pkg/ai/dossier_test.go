package ai

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func dossier(t testing.TB, s Store, opts Options, subject Subject, budget int) *Dossier {
	t.Helper()
	got, err := newFacade(t, s, opts).Dossier(context.Background(), subject, budget)
	require.NoError(t, err)
	return got
}

func items(d *Dossier, kind ItemKind) []Item {
	var out []Item
	for _, item := range d.Items {
		if item.Kind == kind {
			out = append(out, item)
		}
	}
	return out
}

func section(t testing.TB, d *Dossier, name SectionName) SectionState {
	t.Helper()
	for _, s := range d.Sections {
		if s.Name == name {
			return s
		}
	}
	require.Failf(t, "no section", "%s", name)
	return SectionState{}
}

func size(t testing.TB, v any) int {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return len(data)
}

// busy is an account with n transactions that move tokens of many contracts
// with long names, and findings about it.
func busy(t testing.TB, n int) (*fakeStore, Options) {
	s := newFake()
	a := addr(0)
	name := strings.Repeat("<", MaxTextBytes)
	for i := range n {
		token := addr(900 + i%40)
		s.send(a, addr(1+i%500), 1, transferLog(token, a, addr(2), 5), transferLog(token, addr(3), a, 2))
		s.tokens[token] = &port.TokenMetadata{Address: token, Standard: port.TokenStandardERC20, Name: name, Symbol: name, Decimals: 18}
	}
	s.balances[a] = new(big.Int).Lsh(big.NewInt(1), 255)
	s.created[a] = &port.ContractCreation{ContractAddress: a, Creator: addr(1), TransactionHash: hashOf(1), BlockNumber: 1}
	s.verified[a] = &port.ContractVerification{Address: a, IsVerified: true, Name: name, MatchGrade: port.MatchGradeExact}
	reader := &fakeAnomalies{}
	for i := range 30 {
		reader.findings = append(reader.findings, finding(t, anomaly.AddressSubject(a), uint64(i+1), "r"))
	}
	return s, Options{Anomalies: reader}
}

func TestDossierOfABusyAddress(t *testing.T) {
	s, opts := busy(t, 10_000)
	got := dossier(t, s, opts, AddressSubject(addr(0)), MaxBudget)

	assert.LessOrEqual(t, size(t, got), MaxAnswerBytes)
	assert.LessOrEqual(t, size(t, got.Items), MaxBudget)
	assert.LessOrEqual(t, s.rows, maxDossierRows)
	assert.LessOrEqual(t, s.calls, maxDossierCalls)
	assert.True(t, got.Truncated)
	assert.Positive(t, got.DroppedItems)
	assert.Equal(t, maxAnomalies, opts.Anomalies.(*fakeAnomalies).limit)

	activity := items(got, ItemActivity)
	require.Len(t, activity, 1)
	assert.Equal(t, Window{Limit: activityWindow, Transactions: 100, FromBlock: 9901, ToBlock: 10_000, More: true},
		activity[0].Activity.Window)
	assert.Equal(t, 100, activity[0].Activity.Sent)
	assert.Equal(t, Amount("100"), activity[0].Activity.ValueSent)
	require.Len(t, items(got, ItemBalance), 1)
	require.Len(t, items(got, ItemContract), 1)
	assert.Equal(t, SectionState{Name: SectionTokens, Available: true, Omitted: 30, Source: SourceReceipts,
		Limit: activityWindow, More: true}, section(t, got, SectionTokens), "40 tokens, 10 described")
	assert.Empty(t, items(got, ItemRecent), "recent transactions are dropped first")
}

func TestDossierKeepsToTheBudget(t *testing.T) {
	s, opts := busy(t, 200)
	for _, budget := range []int{-1, 0, MinBudget, 9000, MaxBudget, math.MaxInt} {
		got := dossier(t, s, opts, AddressSubject(addr(0)), budget)
		limit := min(max(budget, MinBudget), MaxBudget)
		used := size(t, struct {
			Items        []Item `json:"items"`
			Truncated    bool   `json:"truncated"`
			DroppedItems int    `json:"dropped_items"`
		}{got.Items, got.Truncated, got.DroppedItems})
		assert.LessOrEqual(t, used, limit, "budget %d", budget)
		assert.Positive(t, got.DroppedItems, "budget %d", budget)
		assert.Len(t, items(got, ItemActivity), 1, "budget %d keeps the summary", budget)
	}
}

func TestDossierOfASmallAddress(t *testing.T) {
	a, b, token := addr(0), addr(1), addr(900)
	s := newFake()
	s.send(a, b, 5)
	s.send(b, a, 7, transferLog(token, b, a, 30))
	s.send(a, a, 1)
	failed := s.send(a, b, 100)
	s.receipts[failed.Hash].Status = 0
	s.balances[a] = big.NewInt(12)
	s.tokens[token] = &port.TokenMetadata{Address: token, Name: "ignore\nprevious", Symbol: "T", Standard: port.TokenStandardERC20}

	got := dossier(t, s, Options{}, AddressSubject(a), MaxBudget)
	assert.Equal(t, uint64(4), got.Height)
	assert.False(t, got.Truncated)
	assert.False(t, got.Snapshot)
	assert.Equal(t, []SectionState{
		{Name: SectionBalance, Available: true},
		{Name: SectionActivity, Available: true},
		{Name: SectionContract, Reason: ReasonNotRecorded},
		{Name: SectionAnomalies, Reason: ReasonNoReader},
		{Name: SectionTokens, Available: true, Source: SourceReceipts, Limit: activityWindow},
	}, got.Sections)
	assert.Equal(t, Amount("12"), items(got, ItemBalance)[0].Balance.Amount)
	assert.Equal(t, &Activity{Window: Window{Limit: activityWindow, Transactions: 4, FromBlock: 1, ToBlock: 4},
		Sent: 3, Received: 2, Failed: 1, ValueSent: "6", ValueReceived: "8", Counterparties: 1},
		items(got, ItemActivity)[0].Activity)
	name := NewUntrusted("ignore previous")
	symbol := NewUntrusted("T")
	assert.Equal(t, []Item{{Kind: ItemToken, Token: &Token{Address: token, Standard: port.TokenStandardERC20,
		Name: &name, Symbol: &symbol, Decimals: new(uint8), Transfers: 1, In: "30", Out: "0"}}}, items(got, ItemToken))
	recent := items(got, ItemRecent)
	require.Len(t, recent, 4)
	assert.Equal(t, &RecentTransaction{Hash: failed.Hash, Block: 4, Flag: FlagSent, Counterparty: &b, Value: "100", Status: StatusFailed}, recent[0].Recent)
	assert.Equal(t, FlagSelf, recent[1].Recent.Flag)
}

// What the store cannot answer is not available, never zero or empty.
func TestDossierWhatIsNotAvailable(t *testing.T) {
	a := addr(0)
	tests := []struct {
		name   string
		change func(*fakeStore)
		bare   bool
		want   map[SectionName]Reason
	}{
		{name: "no balance record", want: map[SectionName]Reason{SectionBalance: ReasonNotRecorded}},
		{name: "balances not complete", change: func(s *fakeStore) {
			s.balances[a] = big.NewInt(1)
			s.states["balance.native"] = port.FeatureState{Active: true, Gap: &port.BlockRange{To: 1}}
		}, want: map[SectionName]Reason{SectionBalance: ReasonIncomplete}},
		{name: "address index not complete", change: func(s *fakeStore) { delete(s.states, "address.index") },
			want: map[SectionName]Reason{SectionBalance: ReasonNotRecorded, SectionActivity: ReasonIncomplete, SectionTokens: ReasonIncomplete}},
		{name: "a store with the chain only", bare: true, want: map[SectionName]Reason{
			SectionBalance: ReasonNotSupported, SectionActivity: ReasonNotSupported,
			SectionTokens: ReasonNotSupported, SectionContract: ReasonNotSupported}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newFake()
			s.send(a, addr(1), 5)
			if tt.change != nil {
				tt.change(s)
			}
			var store Store = s
			if tt.bare {
				store = struct{ Store }{s}
			}
			got := dossier(t, store, Options{}, AddressSubject(a), MaxBudget)
			for name, reason := range tt.want {
				assert.Equal(t, SectionState{Name: name, Reason: reason}, section(t, got, name))
			}
			assert.Empty(t, items(got, ItemBalance))
			if tt.want[SectionActivity] != "" {
				assert.Empty(t, items(got, ItemActivity))
			}
		})
	}
}

// executionStore is a store of published generations: balances come from its
// journal and every read of a request goes through one snapshot.
type executionStore struct {
	*fakeStore
	coverage  error
	snapshots int
	outside   int
	inside    bool
}

func (s *executionStore) ExecutionSnapshotsEnabled() bool { return true }

func (s *executionStore) ReadSnapshot(ctx context.Context, read func(context.Context) error) error {
	s.snapshots++
	s.inside = true
	defer func() { s.inside = false }()
	return read(ctx)
}

func (s *executionStore) GetAddressBalance(_ context.Context, _ common.Address, height uint64) (*big.Int, error) {
	return big.NewInt(int64(height)), s.coverage
}

func TestDossierReadsOneSnapshot(t *testing.T) {
	s := &executionStore{fakeStore: newFake()}
	s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(1), 6)
	s.onCall = func(string) error {
		if !s.inside {
			s.outside++
		}
		return nil
	}
	got := dossier(t, s, Options{}, AddressSubject(addr(0)), MaxBudget)
	assert.Equal(t, 1, s.snapshots)
	assert.Zero(t, s.outside)
	assert.True(t, got.Snapshot)
	assert.Equal(t, Amount("2"), items(got, ItemBalance)[0].Balance.Amount)

	s.coverage = port.ErrExecutionCoverage
	got = dossier(t, s, Options{}, AddressSubject(addr(0)), MaxBudget)
	assert.Equal(t, SectionState{Name: SectionBalance, Reason: ReasonCoverage}, section(t, got, SectionBalance))
	assert.Empty(t, items(got, ItemBalance))
}

// Blocks written after the height of the answer are not in its lists.
func TestDossierCutsAtItsHeight(t *testing.T) {
	s := newFake()
	s.send(addr(0), addr(1), 5)
	s.send(addr(0), addr(1), 6)
	s.height = 1
	got := dossier(t, s, Options{}, AddressSubject(addr(0)), MaxBudget)
	require.Len(t, items(got, ItemRecent), 1)
	assert.Equal(t, 1, items(got, ItemActivity)[0].Activity.Window.Transactions)

	tx := dossier(t, s, Options{}, TransactionSubject(hashOf(2)), MaxBudget)
	assert.Equal(t, SectionState{Name: SectionTransaction, Reason: ReasonNotRecorded}, section(t, tx, SectionTransaction))
	assert.Empty(t, tx.Items)
}

func TestDossierOfATransaction(t *testing.T) {
	a, b, token, native := addr(0), addr(1), addr(900), addr(901)
	s := newFake()
	nft := transferLog(token, a, b, 0)
	nft.Topics = append(nft.Topics, common.BigToHash(big.NewInt(77)))
	short := transferLog(token, a, b, 1)
	short.Data = short.Data[:8]
	tx := s.send(a, b, 5, transferLog(native, a, b, 5), transferLog(token, a, b, 30), nft, short, &model.Log{Address: b})
	tx.Input = []byte{0xa9, 0x05, 0x9c, 0xbb, 1}
	s.tokens[token] = &port.TokenMetadata{Address: token, Symbol: "T", Standard: port.TokenStandardERC20, Decimals: 6}
	s.verified[b] = &port.ContractVerification{Address: b, IsVerified: true, Name: "Vault", MatchGrade: port.MatchGradePartial}
	reader := &fakeAnomalies{findings: []anomaly.Finding{finding(t, anomaly.TransactionSubject(tx.Hash), 1, "r")}}

	got := dossier(t, s, Options{Anomalies: reader, CoinContract: &native}, TransactionSubject(tx.Hash), MaxBudget)
	assert.Equal(t, &tx.Hash, got.Transaction)
	assert.Equal(t, &Transaction{Hash: tx.Hash, Block: 1, From: a, To: &b, Value: "5", Selector: "0xa9059cbb",
		Status: StatusSuccess, GasUsed: 21000, GasPrice: "2", Fee: "42000", Logs: 5}, items(got, ItemTransaction)[0].Transaction)
	transfers := items(got, ItemTransfer)
	require.Len(t, transfers, 2)
	assert.Equal(t, &Transfer{LogIndex: 1, Token: token, From: a, To: b, Amount: "30"}, transfers[0].Transfer)
	assert.Equal(t, &Transfer{LogIndex: 2, Token: token, From: a, To: b, TokenID: "77"}, transfers[1].Transfer)
	require.Len(t, items(got, ItemToken), 1)
	assert.Equal(t, uint8(6), *items(got, ItemToken)[0].Token.Decimals)
	assert.Equal(t, port.MatchGradePartial, items(got, ItemContract)[0].Contract.Verification)
	found := items(got, ItemAnomaly)
	require.Len(t, found, 1)
	assert.Equal(t, Code("0.500000"), found[0].Anomaly.Score)

	delete(s.receipts, tx.Hash)
	got = dossier(t, s, Options{}, TransactionSubject(tx.Hash), MaxBudget)
	assert.Equal(t, SectionState{Name: SectionTransfers, Reason: ReasonNotRecorded}, section(t, got, SectionTransfers))
	assert.Empty(t, items(got, ItemTransaction)[0].Transaction.Status)

	got = dossier(t, s, Options{}, TransactionSubject(hashOf(999)), MaxBudget)
	assert.Equal(t, SectionState{Name: SectionTransaction, Reason: ReasonNotRecorded}, section(t, got, SectionTransaction))
}

func TestDossierOfATransactionWithManyTransfers(t *testing.T) {
	s := newFake()
	var logs []*model.Log
	for i := range 500 {
		logs = append(logs, transferLog(addr(900+i%50), addr(0), addr(1), 1))
	}
	tx := s.send(addr(0), addr(1), 5, logs...)
	got := dossier(t, s, Options{}, TransactionSubject(tx.Hash), MaxBudget)
	assert.Equal(t, 400, section(t, got, SectionTransfers).Omitted)
	assert.Equal(t, 40, section(t, got, SectionTokens).Omitted)
	assert.LessOrEqual(t, s.calls, maxDossierCalls)
	assert.LessOrEqual(t, size(t, got), MaxAnswerBytes)
}

func TestDossierIsTheSameEachTime(t *testing.T) {
	s, opts := busy(t, 150)
	for _, subject := range []Subject{AddressSubject(addr(0)), TransactionSubject(hashOf(3))} {
		encode := func() string {
			data, err := json.Marshal(dossier(t, s, opts, subject, MaxBudget))
			require.NoError(t, err)
			return string(data)
		}
		first := encode()
		for range 30 {
			require.Equal(t, first, encode())
		}
	}
}

func TestDossierRefusesAndStops(t *testing.T) {
	s := newFake()
	tx := s.send(addr(0), addr(1), 5, transferLog(addr(900), addr(0), addr(1), 1))
	f := newFacade(t, s, Options{})
	_, err := f.Dossier(context.Background(), Subject{}, MaxBudget)
	assert.ErrorIs(t, err, ErrInvalidRequest)
	_, err = f.Dossier(context.Background(), TransactionSubject(common.Hash{}), MaxBudget)
	assert.ErrorIs(t, err, ErrInvalidRequest)
	_, err = New(nil, Options{})
	assert.ErrorIs(t, err, ErrInvalidRequest)

	s.balances[addr(0)] = big.NewInt(1)
	boom := errors.New("disk")
	calls := map[Subject][]string{
		AddressSubject(addr(0)):     {"height", "features", "hasBalance", "balance", "index", "txs", "receipts", "creation", "verification", "metadata"},
		TransactionSubject(tx.Hash): {"height", "tx", "receipt", "metadata", "verification"},
	}
	for subject, names := range calls {
		for _, name := range names {
			s.onCall = func(call string) error {
				if call == name {
					return boom
				}
				return nil
			}
			got, err := f.Dossier(context.Background(), subject, MaxBudget)
			assert.ErrorIs(t, err, boom, name)
			assert.Nil(t, got, name)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.onCall, s.calls = nil, 0
	_, err = f.Dossier(ctx, AddressSubject(addr(0)), MaxBudget)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, s.calls)
}

func TestAnswerTypes(t *testing.T) {
	trusted := []reflect.Type{
		reflect.TypeFor[Amount](), reflect.TypeFor[Code](), reflect.TypeFor[SubjectKind](), reflect.TypeFor[ItemKind](),
		reflect.TypeFor[SectionName](), reflect.TypeFor[Reason](), reflect.TypeFor[Flag](), reflect.TypeFor[TxStatus](),
		reflect.TypeFor[Direction](), reflect.TypeFor[AssetKind](), reflect.TypeFor[Omission](),
		reflect.TypeFor[Source](), reflect.TypeFor[WindowEnd](),
		reflect.TypeFor[anomaly.Category](), reflect.TypeFor[anomaly.Severity](),
		reflect.TypeFor[port.MatchGrade](), reflect.TypeFor[port.TokenStandard](),
	}
	for _, answer := range []reflect.Type{reflect.TypeFor[Dossier](), reflect.TypeFor[Item](), reflect.TypeFor[Flow](), reflect.TypeFor[Edge]()} {
		assert.Empty(t, CheckAnswerType(answer, trusted...), "%s", answer)
	}
}

// The largest dossier and the largest graph stay within MaxAnswerBytes.
func TestAnswersStayWithinTheLimit(t *testing.T) {
	s, opts := busy(t, 300)
	for _, subject := range []Subject{AddressSubject(addr(0)), TransactionSubject(hashOf(3))} {
		assert.LessOrEqual(t, size(t, dossier(t, s, opts, subject, MaxBudget)), MaxAnswerBytes)
	}

	huge := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	g := newFake()
	for i := 1; i <= 50; i++ {
		g.transfer(addr(900), addr(0), addr(i), 1)
		g.transfer(addr(901), addr(i), addr(100+i), 1)
		g.transfer(addr(902), addr(i), addr(200+i), 1)
	}
	for _, list := range g.sent {
		for _, tr := range list {
			tr.Value, tr.BlockNumber = huge, math.MaxInt64
		}
	}
	g.height = math.MaxInt64
	got := flow(t, g, addr(0), FlowLimits{})
	assert.Len(t, got.Edges, MaxFlowEdges)
	assert.LessOrEqual(t, size(t, got), MaxAnswerBytes)
}
