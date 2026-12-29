package systemcontracts

import (
	"context"
	"errors"
	"fmt"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
	"math/big"
	"testing"
	"time"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"
)

// mockSystemContractWriter implements SystemContractWriter for testing
type mockSystemContractWriter struct {
	mintEvents                []*MintEvent
	burnEvents                []*BurnEvent
	minterConfigEvents        []*MinterConfigEvent
	proposals                 []*Proposal
	proposalVotes             []*ProposalVote
	gasTipEvents              []*GasTipUpdateEvent
	blacklistEvents           []*BlacklistEvent
	memberChangeEvents        []*MemberChangeEvent
	emergencyPauseEvents      []*EmergencyPauseEvent
	depositMintProposals      []*DepositMintProposal
	maxProposalsEvents        []*MaxProposalsUpdateEvent
	proposalExecSkippedEvents []*ProposalExecutionSkippedEvent
	authorizedAccountEvents   []*AuthorizedAccountEvent
	totalSupplyDelta          *big.Int
	activeMinters             map[common.Address]bool
	activeValidators          map[common.Address]bool
	blacklistStatus           map[common.Address]bool
	proposalStatusUpdates     []proposalStatusUpdate
	storeErr                  error
}

type proposalStatusUpdate struct {
	contract   common.Address
	proposalID *big.Int
	status     ProposalStatus
	executedAt uint64
}

func newMockWriter() *mockSystemContractWriter {
	return &mockSystemContractWriter{
		totalSupplyDelta: big.NewInt(0),
		activeMinters:    make(map[common.Address]bool),
		activeValidators: make(map[common.Address]bool),
		blacklistStatus:  make(map[common.Address]bool),
	}
}

func (m *mockSystemContractWriter) StoreMintEvent(_ context.Context, e *MintEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.mintEvents = append(m.mintEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreBurnEvent(_ context.Context, e *BurnEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.burnEvents = append(m.burnEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreMinterConfigEvent(_ context.Context, e *MinterConfigEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.minterConfigEvents = append(m.minterConfigEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreProposal(_ context.Context, p *Proposal) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.proposals = append(m.proposals, p)
	return nil
}
func (m *mockSystemContractWriter) UpdateProposalStatus(_ context.Context, contract common.Address, proposalID *big.Int, status ProposalStatus, executedAt uint64) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.proposalStatusUpdates = append(m.proposalStatusUpdates, proposalStatusUpdate{contract, proposalID, status, executedAt})
	return nil
}
func (m *mockSystemContractWriter) StoreProposalVote(_ context.Context, v *ProposalVote) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.proposalVotes = append(m.proposalVotes, v)
	return nil
}
func (m *mockSystemContractWriter) StoreGasTipUpdateEvent(_ context.Context, e *GasTipUpdateEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.gasTipEvents = append(m.gasTipEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreBlacklistEvent(_ context.Context, e *BlacklistEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.blacklistEvents = append(m.blacklistEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreValidatorChangeEvent(_ context.Context, _ *ValidatorChangeEvent) error {
	return m.storeErr
}
func (m *mockSystemContractWriter) StoreMemberChangeEvent(_ context.Context, e *MemberChangeEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.memberChangeEvents = append(m.memberChangeEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreEmergencyPauseEvent(_ context.Context, e *EmergencyPauseEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.emergencyPauseEvents = append(m.emergencyPauseEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreDepositMintProposal(_ context.Context, p *DepositMintProposal) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.depositMintProposals = append(m.depositMintProposals, p)
	return nil
}
func (m *mockSystemContractWriter) StoreMaxProposalsUpdateEvent(_ context.Context, e *MaxProposalsUpdateEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.maxProposalsEvents = append(m.maxProposalsEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreProposalExecutionSkippedEvent(_ context.Context, e *ProposalExecutionSkippedEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.proposalExecSkippedEvents = append(m.proposalExecSkippedEvents, e)
	return nil
}
func (m *mockSystemContractWriter) StoreAuthorizedAccountEvent(_ context.Context, e *AuthorizedAccountEvent) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.authorizedAccountEvents = append(m.authorizedAccountEvents, e)
	return nil
}
func (m *mockSystemContractWriter) UpdateTotalSupply(_ context.Context, delta *big.Int) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.totalSupplyDelta.Add(m.totalSupplyDelta, delta)
	return nil
}
func (m *mockSystemContractWriter) UpdateActiveMinter(_ context.Context, minter common.Address, _ *big.Int, active bool) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.activeMinters[minter] = active
	return nil
}
func (m *mockSystemContractWriter) UpdateActiveValidator(_ context.Context, validator common.Address, active bool) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.activeValidators[validator] = active
	return nil
}
func (m *mockSystemContractWriter) UpdateBlacklistStatus(_ context.Context, addr common.Address, blacklisted bool) error {
	if m.storeErr != nil {
		return m.storeErr
	}
	m.blacklistStatus[addr] = blacklisted
	return nil
}

// Helper to create a test parser
func newTestParser() (*SystemContractEventParser, *mockSystemContractWriter) {
	mock := newMockWriter()
	parser := NewSystemContractEventParser(mock, zap.NewNop())
	return parser, mock
}

// ========== Core Tests ==========

func TestNewSystemContractEventParser(t *testing.T) {
	parser, _ := newTestParser()
	if parser == nil {
		t.Fatal("expected non-nil parser")
	}
}

func TestSystemContractEventParser_SetEventBus(t *testing.T) {
	parser, _ := newTestParser()
	bus := events.NewEventBus(100, 100)
	parser.SetEventBus(bus)
	if parser.publish == nil {
		t.Error("expected event bus to be set")
	}
}

func TestSystemContractEventParser_SetPublisher(t *testing.T) {
	parser, _ := newTestParser()
	var got []events.Event
	parser.SetPublisher(func(ev events.Event) bool { got = append(got, ev); return true })
	parser.publishEvent(common.Address{}, SystemContractEventMint, &model.Log{BlockNumber: 7}, nil)
	if len(got) != 1 || got[0].(*SystemContractEvent).BlockNumber != 7 {
		t.Fatalf("published %v", got)
	}
}

func TestSystemContractEventParser_PublishEvent_NilBus(t *testing.T) {
	parser, _ := newTestParser()
	// Should not panic with nil eventBus
	parser.publishEvent(common.Address{}, SystemContractEventMint, &model.Log{}, nil)
}

func TestSystemContractEventParser_PublishEvent_WithBus(t *testing.T) {
	parser, _ := newTestParser()
	bus := events.NewEventBus(100, 100)
	parser.SetEventBus(bus)
	// Should not panic
	parser.publishEvent(common.Address{}, SystemContractEventMint, &model.Log{}, map[string]interface{}{"test": "value"})
}

// ========== ParseAndIndexLogs Tests ==========

func TestParseAndIndexLogs_Empty(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()
	if err := parser.ParseAndIndexLogs(ctx, nil); err != nil {
		t.Fatalf("expected no error: %v", err)
	}
}

func TestParseAndIndexLogs_NonSystemContract(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()
	log := &model.Log{
		Address: common.HexToAddress("0xdead"),
		Topics:  []common.Hash{common.HexToHash("0xbeef")},
	}
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("expected no error for non-system contract: %v", err)
	}
}

func TestParseAndIndexLogs_NoTopics(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()
	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{},
	}
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("expected no error for log with no topics: %v", err)
	}
}

func TestParseAndIndexLogs_UnknownEvent(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()
	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{common.HexToHash("0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef")},
	}
	// Unknown events are silently skipped
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("expected no error for unknown event: %v", err)
	}
}

func TestParseAndIndexLogs_ContinuesOnError(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	// Mint event with invalid data (wrong topic count) - will error but continue
	invalidLog := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{EventSigMint}, // Missing indexed topics
	}
	validLog := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{common.HexToHash("0xffffffff")}, // Unknown, silently skipped
	}

	// Should not return error even though first log fails
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{invalidLog, validLog}); err != nil {
		t.Fatalf("expected no error (continues on error): %v", err)
	}
}

func TestParseAndIndexLogs_ReturnsStorageFailure(t *testing.T) {
	parser, mock := newTestParser()
	mock.storeErr = errors.New("disk full")
	mint := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics: []common.Hash{EventSigMint,
			common.BytesToHash(common.HexToAddress("0xaa").Bytes()), common.BytesToHash(common.HexToAddress("0xbb").Bytes())},
		Data: common.LeftPadBytes(big.NewInt(1).Bytes(), 32),
	}
	// A block must not commit without an event it failed to store.
	if err := parser.ParseAndIndexLogs(context.Background(), []*model.Log{mint}); err == nil {
		t.Fatal("expected the storage failure to be returned")
	}

	// A vote on a proposal the index does not have is data, not a failure.
	mock.storeErr = fmt.Errorf("proposal 7: %w", port.ErrNotFound)
	approved := &model.Log{
		Address: GovMinterAddress,
		Topics: []common.Hash{EventSigProposalApproved, common.BigToHash(big.NewInt(7)),
			common.BytesToHash(common.HexToAddress("0xcc").Bytes())},
		Data: append(common.LeftPadBytes([]byte{1}, 32), common.LeftPadBytes([]byte{2}, 32)...),
	}
	if err := parser.ParseAndIndexLogs(context.Background(), []*model.Log{approved}); err != nil {
		t.Fatalf("missing proposal must be skipped: %v", err)
	}
}

// Both the NativeCoinAdapter and the GovMasterMinter emit MinterConfigured
// for one configuration; the record keeps which contract emitted it.
func TestMinterConfiguredKeepsContract(t *testing.T) {
	parser, mock := newTestParser()
	minter := common.HexToAddress("0xaa")
	logFrom := func(addr common.Address, index uint) *model.Log {
		return &model.Log{Address: addr, Index: index,
			Topics: []common.Hash{EventSigMinterConfigured, common.BytesToHash(minter.Bytes())},
			Data:   common.LeftPadBytes(big.NewInt(100).Bytes(), 32)}
	}
	logs := []*model.Log{logFrom(NativeCoinAdapterAddress, 0), logFrom(GovMasterMinterAddress, 1)}
	if err := parser.ParseAndIndexLogs(context.Background(), logs); err != nil {
		t.Fatal(err)
	}
	if len(mock.minterConfigEvents) != 2 {
		t.Fatalf("want 2 records, got %d", len(mock.minterConfigEvents))
	}
	if mock.minterConfigEvents[0].Contract != NativeCoinAdapterAddress || mock.minterConfigEvents[1].Contract != GovMasterMinterAddress {
		t.Fatalf("contracts not kept: %v %v", mock.minterConfigEvents[0].Contract, mock.minterConfigEvents[1].Contract)
	}
}

// TestRefundAndAuthorizationEventsArePublished covers GovMinter v2 refunds
// and the NativeCoinAdapter's EIP-3009 events.
func TestRefundAndAuthorizationEventsArePublished(t *testing.T) {
	parser, _ := newTestParser()
	bus := events.NewEventBus(100, 100)
	go bus.Run()
	defer bus.Stop()
	sub := bus.Subscribe("t", []events.EventType{EventTypeSystemContract}, nil, 10)
	parser.SetEventBus(bus)

	addrTopic := func(a string) common.Hash { return common.BytesToHash(common.HexToAddress(a).Bytes()) }
	amount := common.LeftPadBytes(big.NewInt(9).Bytes(), 32)
	logs := []*model.Log{
		{Address: GovMinterAddress, Topics: []common.Hash{EventSigBurnDepositRefunded, common.BigToHash(big.NewInt(3)), addrTopic("0xaa")}, Data: amount},
		{Address: GovMinterAddress, Topics: []common.Hash{EventSigBurnRefundClaimed, addrTopic("0xaa")}, Data: amount},
		{Address: NativeCoinAdapterAddress, Topics: []common.Hash{EventSigAuthorizationUsed, addrTopic("0xbb"), common.HexToHash("0x01")}},
		{Address: NativeCoinAdapterAddress, Topics: []common.Hash{EventSigAuthorizationCanceled, addrTopic("0xbb"), common.HexToHash("0x02")}},
	}
	if err := parser.ParseAndIndexLogs(context.Background(), logs); err != nil {
		t.Fatal(err)
	}
	want := []SystemContractEventType{SystemContractEventBurnDepositRefunded, SystemContractEventBurnRefundClaimed,
		SystemContractEventAuthorizationUsed, SystemContractEventAuthorizationCanceled}
	for i, w := range want {
		select {
		case ev := <-sub.Channel:
			if got := ev.(*SystemContractEvent).EventName; got != w {
				t.Fatalf("event %d: got %s, want %s", i, got, w)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("event %d (%s) not published", i, w)
		}
	}
}

// ========== Mint Event Tests ==========

func TestParseMintEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	minter := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	to := common.HexToAddress("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	amount := big.NewInt(1000)

	log := &model.Log{
		Address:     NativeCoinAdapterAddress,
		Topics:      []common.Hash{EventSigMint, common.BytesToHash(minter.Bytes()), common.BytesToHash(to.Bytes())},
		Data:        common.LeftPadBytes(amount.Bytes(), 32),
		BlockNumber: 100,
		TxHash:      common.HexToHash("0xabc"),
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("ParseAndIndexLogs error: %v", err)
	}

	if len(mock.mintEvents) != 1 {
		t.Fatalf("expected 1 mint event, got %d", len(mock.mintEvents))
	}
	if mock.mintEvents[0].Minter != minter {
		t.Errorf("expected minter %s, got %s", minter.Hex(), mock.mintEvents[0].Minter.Hex())
	}
	if mock.mintEvents[0].To != to {
		t.Errorf("expected to %s, got %s", to.Hex(), mock.mintEvents[0].To.Hex())
	}
	if mock.mintEvents[0].Amount.Cmp(amount) != 0 {
		t.Errorf("expected amount %s, got %s", amount, mock.mintEvents[0].Amount)
	}
	if mock.totalSupplyDelta.Cmp(amount) != 0 {
		t.Errorf("expected total supply delta %s, got %s", amount, mock.totalSupplyDelta)
	}
}

func TestParseMintEvent_InvalidTopics(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{EventSigMint}, // Missing indexed topics
		Data:    common.LeftPadBytes(big.NewInt(1).Bytes(), 32),
	}

	// Error is logged but doesn't stop processing
	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}

func TestParseMintEvent_InvalidData(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	minter := common.HexToAddress("0xaaaa")
	to := common.HexToAddress("0xbbbb")

	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{EventSigMint, common.BytesToHash(minter.Bytes()), common.BytesToHash(to.Bytes())},
		Data:    []byte{0x01, 0x02}, // Invalid data length
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}

// ========== Burn Event Tests ==========

func TestParseBurnEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	burner := common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	amount := big.NewInt(500)

	log := &model.Log{
		Address:     NativeCoinAdapterAddress,
		Topics:      []common.Hash{EventSigBurn, common.BytesToHash(burner.Bytes())},
		Data:        common.LeftPadBytes(amount.Bytes(), 32),
		BlockNumber: 200,
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(mock.burnEvents) != 1 {
		t.Fatalf("expected 1 burn event, got %d", len(mock.burnEvents))
	}
	if mock.burnEvents[0].Burner != burner {
		t.Errorf("expected burner %s", burner.Hex())
	}
	// Total supply should decrease
	expected := new(big.Int).Neg(amount)
	if mock.totalSupplyDelta.Cmp(expected) != 0 {
		t.Errorf("expected total supply delta %s, got %s", expected, mock.totalSupplyDelta)
	}
}

// ========== Minter Config Event Tests ==========

func TestParseMinterConfiguredEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	minter := common.HexToAddress("0xaaaa")
	allowance := big.NewInt(10000)

	log := &model.Log{
		Address:     NativeCoinAdapterAddress,
		Topics:      []common.Hash{EventSigMinterConfigured, common.BytesToHash(minter.Bytes())},
		Data:        common.LeftPadBytes(allowance.Bytes(), 32),
		BlockNumber: 300,
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(mock.minterConfigEvents) != 1 {
		t.Fatalf("expected 1 minter config event, got %d", len(mock.minterConfigEvents))
	}
	if mock.minterConfigEvents[0].Action != "configured" {
		t.Errorf("expected action 'configured', got '%s'", mock.minterConfigEvents[0].Action)
	}
	if !mock.activeMinters[minter] {
		t.Error("expected minter to be active")
	}
}

func TestParseMinterRemovedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	minter := common.HexToAddress("0xaaaa")
	log := &model.Log{
		Address:     NativeCoinAdapterAddress,
		Topics:      []common.Hash{EventSigMinterRemoved, common.BytesToHash(minter.Bytes())},
		BlockNumber: 400,
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(mock.minterConfigEvents) != 1 {
		t.Fatalf("expected 1 minter config event")
	}
	if mock.minterConfigEvents[0].Action != "removed" {
		t.Errorf("expected action 'removed'")
	}
}

func TestParseMasterMinterChangedEvent(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	newMaster := common.HexToAddress("0xbbbb")
	log := &model.Log{
		Address:     NativeCoinAdapterAddress,
		Topics:      []common.Hash{EventSigMasterMinterChanged, common.BytesToHash(newMaster.Bytes())},
		BlockNumber: 500,
	}

	// Informational only, should not error
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}
}

func TestParseMasterMinterChangedEventWithoutItsTopic(t *testing.T) {
	parser, _ := newTestParser()
	log := &model.Log{Address: NativeCoinAdapterAddress, Topics: []common.Hash{EventSigMasterMinterChanged}}
	if err := parser.parseMasterMinterChangedEvent(context.Background(), log); err == nil {
		t.Fatal("an event without its topic must be refused")
	}
}

// ========== Proposal Event Tests ==========

func TestParseProposalCreatedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(1)
	proposer := common.HexToAddress("0xaaaa")
	actionType := common.LeftPadBytes([]byte("addMember"), 32)
	memberVersion := common.LeftPadBytes(big.NewInt(1).Bytes(), 32)
	requiredApprovals := common.LeftPadBytes(big.NewInt(3).Bytes(), 32)
	// callData offset (pointing to offset 128) + callData length (4) + callData
	callDataOffset := common.LeftPadBytes(big.NewInt(128).Bytes(), 32)
	callDataLength := common.LeftPadBytes(big.NewInt(4).Bytes(), 32)
	callData := common.RightPadBytes([]byte{0x01, 0x02, 0x03, 0x04}, 32)

	data := make([]byte, 0, 224)
	data = append(data, actionType...)
	data = append(data, memberVersion...)
	data = append(data, requiredApprovals...)
	data = append(data, callDataOffset...)
	data = append(data, callDataLength...)
	data = append(data, callData...)

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigProposalCreated, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(proposer.Bytes())},
		Data:        data,
		BlockNumber: 600,
		TxHash:      common.HexToHash("0xdef"),
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(mock.proposals) != 1 {
		t.Fatalf("expected 1 proposal, got %d", len(mock.proposals))
	}
	if mock.proposals[0].ProposalID.Cmp(proposalID) != 0 {
		t.Errorf("expected proposal ID %s", proposalID)
	}
	if mock.proposals[0].Proposer != proposer {
		t.Errorf("expected proposer %s", proposer.Hex())
	}
	if mock.proposals[0].Status != ProposalStatusVoting {
		t.Errorf("expected status Voting")
	}
}

func TestParseProposalCreatedEvent_DataTooShort(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address: GovValidatorAddress,
		Topics:  []common.Hash{EventSigProposalCreated, common.BytesToHash(big.NewInt(1).Bytes()), common.BytesToHash(common.Address{}.Bytes())},
		Data:    []byte{0x01}, // Too short
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}

func TestParseProposalVotedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(1)
	voter := common.HexToAddress("0xaaaa")
	// approval=true (uint256), approved=2 (uint256), rejected=1 (uint256)
	data := make([]byte, 96)
	copy(data[31:32], []byte{0x01})       // approval = true
	copy(data[62:64], []byte{0x00, 0x02}) // approved = 2
	copy(data[94:96], []byte{0x00, 0x01}) // rejected = 1

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigProposalVoted, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(voter.Bytes())},
		Data:        data,
		BlockNumber: 700,
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(mock.proposalVotes) != 1 {
		t.Fatalf("expected 1 vote, got %d", len(mock.proposalVotes))
	}
	if !mock.proposalVotes[0].Approval {
		t.Error("expected approval=true")
	}
}

func TestParseProposalApprovedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(1)
	approver := common.HexToAddress("0xaaaa")

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigProposalApproved, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(approver.Bytes())},
		BlockNumber: 800,
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(mock.proposalStatusUpdates) != 1 {
		t.Fatalf("expected 1 status update")
	}
	if mock.proposalStatusUpdates[0].status != ProposalStatusApproved {
		t.Errorf("expected Approved status")
	}
}

func TestParseProposalRejectedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(2)
	log := &model.Log{
		Address: GovValidatorAddress,
		Topics:  []common.Hash{EventSigProposalRejected, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(common.Address{}.Bytes())},
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
	if len(mock.proposalStatusUpdates) != 1 || mock.proposalStatusUpdates[0].status != ProposalStatusRejected {
		t.Error("expected Rejected status update")
	}
}

func TestParseProposalExecutedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(3)
	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigProposalExecuted, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(common.Address{}.Bytes())},
		Data:        common.BigToHash(big.NewInt(1)).Bytes(),
		BlockNumber: 900,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
	if len(mock.proposalStatusUpdates) != 1 || mock.proposalStatusUpdates[0].status != ProposalStatusExecuted {
		t.Error("expected Executed status update")
	}
}

func TestParseProposalFailedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(4)
	log := &model.Log{
		Address: GovValidatorAddress,
		Topics:  []common.Hash{EventSigProposalFailed, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(common.Address{}.Bytes())},
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
	if len(mock.proposalStatusUpdates) != 1 || mock.proposalStatusUpdates[0].status != ProposalStatusFailed {
		t.Error("expected Failed status update")
	}
}

func TestParseProposalExpiredEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(5)
	log := &model.Log{
		Address: GovValidatorAddress,
		Topics:  []common.Hash{EventSigProposalExpired, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(common.Address{}.Bytes())},
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
	if len(mock.proposalStatusUpdates) != 1 || mock.proposalStatusUpdates[0].status != ProposalStatusExpired {
		t.Error("expected Expired status update")
	}
}

func TestParseProposalCancelledEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(6)
	log := &model.Log{
		Address: GovValidatorAddress,
		Topics:  []common.Hash{EventSigProposalCancelled, common.BytesToHash(proposalID.Bytes()), common.BytesToHash(common.Address{}.Bytes())},
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
	if len(mock.proposalStatusUpdates) != 1 || mock.proposalStatusUpdates[0].status != ProposalStatusCancelled {
		t.Error("expected Cancelled status update")
	}
}

// ========== Member Event Tests ==========

func TestParseMemberAddedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	member := common.HexToAddress("0xcccc")
	// Data: totalMembers (32) + newQuorum (32)
	data := make([]byte, 64)
	copy(data[0:32], common.LeftPadBytes(big.NewInt(5).Bytes(), 32))  // totalMembers = 5
	copy(data[32:64], common.LeftPadBytes(big.NewInt(3).Bytes(), 32)) // newQuorum = 3

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigMemberAdded, common.BytesToHash(member.Bytes())},
		Data:        data,
		BlockNumber: 1000,
	}

	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}

	if len(mock.memberChangeEvents) != 1 {
		t.Fatalf("expected 1 member change event")
	}
	if mock.memberChangeEvents[0].Action != "added" {
		t.Errorf("expected action 'added'")
	}
	if !mock.activeValidators[member] {
		t.Error("expected validator to be active")
	}
}

func TestParseMemberRemovedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	member := common.HexToAddress("0xcccc")
	data := make([]byte, 64)
	copy(data[0:32], common.LeftPadBytes(big.NewInt(4).Bytes(), 32))
	copy(data[32:64], common.LeftPadBytes(big.NewInt(2).Bytes(), 32))

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigMemberRemoved, common.BytesToHash(member.Bytes())},
		Data:        data,
		BlockNumber: 1100,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.memberChangeEvents) != 1 {
		t.Fatalf("expected 1 member change event")
	}
	if mock.memberChangeEvents[0].Action != "removed" {
		t.Errorf("expected action 'removed'")
	}
}

func TestParseMemberChangedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	oldMember := common.HexToAddress("0xcccc")
	newMember := common.HexToAddress("0xdddd")

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigMemberChanged, common.BytesToHash(oldMember.Bytes()), common.BytesToHash(newMember.Bytes())},
		BlockNumber: 1200,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.memberChangeEvents) != 1 {
		t.Fatalf("expected 1 member change event")
	}
	if mock.memberChangeEvents[0].Action != "changed" {
		t.Errorf("expected action 'changed'")
	}
}

// ========== GasTip Event Tests ==========

func TestParseGasTipUpdatedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	updater := common.HexToAddress("0xaaaa")
	data := make([]byte, 64)
	copy(data[0:32], common.LeftPadBytes(big.NewInt(100).Bytes(), 32))  // oldTip
	copy(data[32:64], common.LeftPadBytes(big.NewInt(200).Bytes(), 32)) // newTip

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigGasTipUpdated, common.BytesToHash(updater.Bytes())},
		Data:        data,
		BlockNumber: 1300,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.gasTipEvents) != 1 {
		t.Fatalf("expected 1 gas tip event, got %d", len(mock.gasTipEvents))
	}
	if mock.gasTipEvents[0].NewTip.Cmp(big.NewInt(200)) != 0 {
		t.Errorf("expected newTip 200")
	}
}

// ========== Emergency Pause Event Tests ==========

func TestParseEmergencyPausedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(10)
	log := &model.Log{
		Address:     GovMasterMinterAddress,
		Topics:      []common.Hash{EventSigEmergencyPaused, common.BytesToHash(proposalID.Bytes())},
		BlockNumber: 1400,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.emergencyPauseEvents) != 1 {
		t.Fatalf("expected 1 emergency pause event")
	}
	if mock.emergencyPauseEvents[0].Action != "paused" {
		t.Errorf("expected action 'paused', got '%s'", mock.emergencyPauseEvents[0].Action)
	}
}

func TestParseEmergencyUnpausedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(11)
	log := &model.Log{
		Address:     GovMasterMinterAddress,
		Topics:      []common.Hash{EventSigEmergencyUnpaused, common.BytesToHash(proposalID.Bytes())},
		BlockNumber: 1500,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.emergencyPauseEvents) != 1 {
		t.Fatalf("expected 1 emergency pause event")
	}
	if mock.emergencyPauseEvents[0].Action != "unpaused" {
		t.Errorf("expected action 'unpaused'")
	}
}

// ========== DepositMintProposed Event Tests ==========

func TestParseDepositMintProposedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	proposalID := big.NewInt(20)
	depositIDHash := common.HexToHash("0x1234")
	requester := common.HexToAddress("0xaaaa")
	beneficiary := common.HexToAddress("0xbbbb")
	amount := big.NewInt(5000)

	// Data: beneficiary (32 padded) + amount (32) + bankRef offset (32) + bankRef length (32) + bankRef data
	data := make([]byte, 0, 192)
	data = append(data, common.LeftPadBytes(beneficiary.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(amount.Bytes(), 32)...)
	data = append(data, common.LeftPadBytes(big.NewInt(96).Bytes(), 32)...) // offset to bankRef
	data = append(data, common.LeftPadBytes(big.NewInt(7).Bytes(), 32)...)  // bankRef length
	data = append(data, common.RightPadBytes([]byte("REF-001"), 32)...)     // bankRef data

	log := &model.Log{
		Address:     GovMinterAddress,
		Topics:      []common.Hash{EventSigDepositMintProposed, common.BytesToHash(proposalID.Bytes()), depositIDHash, common.BytesToHash(requester.Bytes())},
		Data:        data,
		BlockNumber: 1600,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.depositMintProposals) != 1 {
		t.Fatalf("expected 1 deposit mint proposal, got %d", len(mock.depositMintProposals))
	}
	if mock.depositMintProposals[0].Amount.Cmp(amount) != 0 {
		t.Errorf("expected amount %s", amount)
	}
	if mock.depositMintProposals[0].BankReference != "REF-001" {
		t.Errorf("expected bank reference 'REF-001', got '%s'", mock.depositMintProposals[0].BankReference)
	}
}

// ========== BurnPrepaid/BurnExecuted Event Tests ==========

func TestParseBurnPrepaidEvent(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	user := common.HexToAddress("0xaaaa")
	amount := big.NewInt(300)

	log := &model.Log{
		Address:     GovMinterAddress,
		Topics:      []common.Hash{EventSigBurnPrepaid, common.BytesToHash(user.Bytes())},
		Data:        common.LeftPadBytes(amount.Bytes(), 32),
		BlockNumber: 1700,
	}

	// Informational only, should not error
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}
}

func TestParseBurnExecutedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	from := common.HexToAddress("0xaaaa")
	amount := big.NewInt(400)

	// Data: offset (32) + length (32) + string data
	data := make([]byte, 0, 128)
	data = append(data, common.LeftPadBytes(big.NewInt(32).Bytes(), 32)...) // offset
	data = append(data, common.LeftPadBytes(big.NewInt(6).Bytes(), 32)...)  // length
	data = append(data, common.RightPadBytes([]byte("WD-001"), 32)...)      // withdrawalId

	log := &model.Log{
		Address:     GovMinterAddress,
		Topics:      []common.Hash{EventSigBurnExecuted, common.BytesToHash(from.Bytes()), common.BytesToHash(amount.Bytes())},
		Data:        data,
		BlockNumber: 1800,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.burnEvents) != 1 {
		t.Fatalf("expected 1 burn event, got %d", len(mock.burnEvents))
	}
	if mock.burnEvents[0].WithdrawalID != "WD-001" {
		t.Errorf("expected withdrawalId 'WD-001', got '%s'", mock.burnEvents[0].WithdrawalID)
	}
}

// ========== Blacklist Event Tests ==========

func TestParseAddressBlacklistedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	account := common.HexToAddress("0xbad")
	proposalID := big.NewInt(30)

	log := &model.Log{
		Address:     GovCouncilAddress,
		Topics:      []common.Hash{EventSigAddressBlacklisted, common.BytesToHash(account.Bytes()), common.BytesToHash(proposalID.Bytes())},
		BlockNumber: 1900,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.blacklistEvents) != 1 {
		t.Fatalf("expected 1 blacklist event")
	}
	if mock.blacklistEvents[0].Action != "blacklisted" {
		t.Errorf("expected action 'blacklisted'")
	}
	if !mock.blacklistStatus[account] {
		t.Error("expected account to be blacklisted")
	}
}

func TestParseAddressUnblacklistedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	account := common.HexToAddress("0xbad")
	proposalID := big.NewInt(31)

	log := &model.Log{
		Address:     GovCouncilAddress,
		Topics:      []common.Hash{EventSigAddressUnblacklisted, common.BytesToHash(account.Bytes()), common.BytesToHash(proposalID.Bytes())},
		BlockNumber: 2000,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.blacklistEvents) != 1 {
		t.Fatalf("expected 1 blacklist event")
	}
	if mock.blacklistEvents[0].Action != "unblacklisted" {
		t.Errorf("expected action 'unblacklisted'")
	}
}

// ========== AuthorizedAccount Event Tests ==========

func TestParseAuthorizedAccountAddedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	account := common.HexToAddress("0xaaaa")
	proposalID := big.NewInt(40)

	log := &model.Log{
		Address:     GovCouncilAddress,
		Topics:      []common.Hash{EventSigAuthorizedAccountAdded, common.BytesToHash(account.Bytes()), common.BytesToHash(proposalID.Bytes())},
		BlockNumber: 2100,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.authorizedAccountEvents) != 1 {
		t.Fatalf("expected 1 authorized account event")
	}
	if mock.authorizedAccountEvents[0].Action != "added" {
		t.Errorf("expected action 'added'")
	}
}

func TestParseAuthorizedAccountRemovedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	account := common.HexToAddress("0xaaaa")
	proposalID := big.NewInt(41)

	log := &model.Log{
		Address:     GovCouncilAddress,
		Topics:      []common.Hash{EventSigAuthorizedAccountRemoved, common.BytesToHash(account.Bytes()), common.BytesToHash(proposalID.Bytes())},
		BlockNumber: 2200,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.authorizedAccountEvents) != 1 {
		t.Fatalf("expected 1 authorized account event")
	}
	if mock.authorizedAccountEvents[0].Action != "removed" {
		t.Errorf("expected action 'removed'")
	}
}

// ========== MaxProposals/ProposalExecutionSkipped Tests ==========

func TestParseMaxProposalsPerMemberUpdatedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	data := make([]byte, 64)
	copy(data[0:32], common.LeftPadBytes(big.NewInt(5).Bytes(), 32))   // oldMax = 5
	copy(data[32:64], common.LeftPadBytes(big.NewInt(10).Bytes(), 32)) // newMax = 10

	log := &model.Log{
		Address:     GovCouncilAddress,
		Topics:      []common.Hash{EventSigMaxProposalsPerMemberUpdated},
		Data:        data,
		BlockNumber: 2300,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.maxProposalsEvents) != 1 {
		t.Fatalf("expected 1 max proposals event")
	}
	if mock.maxProposalsEvents[0].OldMax != 5 {
		t.Errorf("expected oldMax=5, got %d", mock.maxProposalsEvents[0].OldMax)
	}
	if mock.maxProposalsEvents[0].NewMax != 10 {
		t.Errorf("expected newMax=10, got %d", mock.maxProposalsEvents[0].NewMax)
	}
}

func TestParseProposalExecutionSkippedEvent(t *testing.T) {
	parser, mock := newTestParser()
	ctx := context.Background()

	account := common.HexToAddress("0xaaaa")
	proposalID := big.NewInt(50)

	// Data: offset (32) + reason length (32) + reason data
	data := make([]byte, 0, 128)
	data = append(data, common.LeftPadBytes(big.NewInt(32).Bytes(), 32)...)    // offset
	data = append(data, common.LeftPadBytes(big.NewInt(14).Bytes(), 32)...)    // length
	data = append(data, common.RightPadBytes([]byte("already paused"), 32)...) // reason

	log := &model.Log{
		Address:     GovCouncilAddress,
		Topics:      []common.Hash{EventSigProposalExecutionSkipped, common.BytesToHash(account.Bytes()), common.BytesToHash(proposalID.Bytes())},
		Data:        data,
		BlockNumber: 2400,
	}

	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})

	if len(mock.proposalExecSkippedEvents) != 1 {
		t.Fatalf("expected 1 proposal execution skipped event")
	}
	if mock.proposalExecSkippedEvents[0].Reason != "already paused" {
		t.Errorf("expected reason 'already paused', got '%s'", mock.proposalExecSkippedEvents[0].Reason)
	}
}

// ========== Informational Event Tests ==========

func TestParseQuorumUpdatedEvent(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address:     GovValidatorAddress,
		Topics:      []common.Hash{EventSigQuorumUpdated},
		Data:        make([]byte, 64), // oldQuorum + newQuorum
		BlockNumber: 2500,
	}

	// Informational only
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}
}

func TestParseMaxMinterAllowanceUpdatedEvent(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	data := make([]byte, 64)
	copy(data[24:32], big.NewInt(1000).Bytes())
	copy(data[56:64], big.NewInt(2000).Bytes())

	log := &model.Log{
		Address:     GovMasterMinterAddress,
		Topics:      []common.Hash{EventSigMaxMinterAllowanceUpdated},
		Data:        data,
		BlockNumber: 2600,
	}

	// Informational only
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}
}

func TestParseMaxMinterAllowanceUpdatedEvent_ShortData(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address:     GovMasterMinterAddress,
		Topics:      []common.Hash{EventSigMaxMinterAllowanceUpdated},
		Data:        []byte{0x01}, // Short data
		BlockNumber: 2700,
	}

	// Should not error
	if err := parser.ParseAndIndexLogs(ctx, []*model.Log{log}); err != nil {
		t.Fatalf("error: %v", err)
	}
}

// ========== Storage Error Tests ==========

func TestParseMintEvent_StorageError(t *testing.T) {
	parser, mock := newTestParser()
	mock.storeErr = fmt.Errorf("storage unavailable")
	ctx := context.Background()

	minter := common.HexToAddress("0xaaaa")
	to := common.HexToAddress("0xbbbb")

	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{EventSigMint, common.BytesToHash(minter.Bytes()), common.BytesToHash(to.Bytes())},
		Data:    common.LeftPadBytes(big.NewInt(100).Bytes(), 32),
	}

	// Error is logged but ParseAndIndexLogs continues
	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}

// ========== isSystemContract Tests ==========

func TestIsSystemContract(t *testing.T) {
	tests := []struct {
		addr     common.Address
		expected bool
	}{
		{NativeCoinAdapterAddress, true},
		{GovValidatorAddress, true},
		{GovMasterMinterAddress, true},
		{GovMinterAddress, true},
		{GovCouncilAddress, true},
		{common.HexToAddress("0xdead"), false},
		{common.Address{}, false},
	}

	for _, tt := range tests {
		result := isSystemContract(tt.addr)
		if result != tt.expected {
			t.Errorf("isSystemContract(%s) = %v, want %v", tt.addr.Hex(), result, tt.expected)
		}
	}
}

// ========== Topic Validation Tests ==========

func TestParseBurnEvent_InvalidTopics(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{EventSigBurn}, // Missing indexed topic
		Data:    common.LeftPadBytes(big.NewInt(1).Bytes(), 32),
	}
	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}

func TestParseMinterConfiguredEvent_InvalidTopics(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{EventSigMinterConfigured}, // Missing indexed topic
		Data:    common.LeftPadBytes(big.NewInt(1).Bytes(), 32),
	}
	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}

func TestParseMinterRemovedEvent_InvalidTopics(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address: NativeCoinAdapterAddress,
		Topics:  []common.Hash{EventSigMinterRemoved}, // Missing indexed topic
	}
	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}

func TestParseEmergencyPausedEvent_InvalidTopics(t *testing.T) {
	parser, _ := newTestParser()
	ctx := context.Background()

	log := &model.Log{
		Address: GovMasterMinterAddress,
		Topics:  []common.Hash{EventSigEmergencyPaused}, // Missing indexed topic
	}
	_ = parser.ParseAndIndexLogs(ctx, []*model.Log{log})
}
