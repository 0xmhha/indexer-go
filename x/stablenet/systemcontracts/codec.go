package systemcontracts

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/rlp"
)

// errCodecTruncated reports input that ends inside a field.
var errCodecTruncated = errors.New("data too short")

// errCodecLength reports a length prefix that exceeds the remaining input.
var errCodecLength = errors.New("invalid length")

// reader is a bounds-checked cursor over the custom binary formats. The first
// failure is kept in err and every later read returns zero values, so a
// decoder checks err once at the end. Length prefixes are compared with the
// remaining input as uint64 before any conversion to int or allocation.
type reader struct {
	data []byte
	off  int
	err  error
}

// fixed returns the next n bytes, or nil and records an error if fewer remain.
func (r *reader) fixed(n int) []byte {
	if r.err != nil {
		return nil
	}
	if n < 0 || n > len(r.data)-r.off {
		r.err = fmt.Errorf("%w for field at offset %d", errCodecTruncated, r.off)
		return nil
	}
	b := r.data[r.off : r.off+n]
	r.off += n
	return b
}

func (r *reader) u8() byte {
	if b := r.fixed(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.fixed(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (r *reader) u64() uint64 {
	if b := r.fixed(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

// lenPrefixed reads an 8-byte length and that many bytes. The returned slice
// aliases the input.
func (r *reader) lenPrefixed(field string) []byte {
	n := r.u64()
	if r.err != nil {
		return nil
	}
	if n > uint64(len(r.data)-r.off) {
		r.err = fmt.Errorf("%w: %s length %d exceeds remaining %d bytes", errCodecLength, field, n, len(r.data)-r.off)
		return nil
	}
	return r.fixed(int(n)) //nolint:gosec // n is at most len(data)
}

// System Contract Event Encoders

// EncodeMintEvent encodes a MintEvent using RLP
func EncodeMintEvent(event *MintEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, event); err != nil {
		return nil, fmt.Errorf("failed to encode mint event: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeMintEvent decodes a MintEvent from RLP
func DecodeMintEvent(data []byte) (*MintEvent, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var event MintEvent
	if err := rlp.DecodeBytes(data, &event); err != nil {
		return nil, fmt.Errorf("failed to decode mint event: %w", err)
	}

	return &event, nil
}

// EncodeBurnEvent encodes a BurnEvent using RLP
func EncodeBurnEvent(event *BurnEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, event); err != nil {
		return nil, fmt.Errorf("failed to encode burn event: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeBurnEvent decodes a BurnEvent from RLP
func DecodeBurnEvent(data []byte) (*BurnEvent, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var event BurnEvent
	if err := rlp.DecodeBytes(data, &event); err != nil {
		return nil, fmt.Errorf("failed to decode burn event: %w", err)
	}

	return &event, nil
}

// EncodeMinterConfigEvent encodes a MinterConfigEvent using RLP
func EncodeMinterConfigEvent(event *MinterConfigEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, event); err != nil {
		return nil, fmt.Errorf("failed to encode minter config event: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeMinterConfigEvent decodes a MinterConfigEvent from RLP
func DecodeMinterConfigEvent(data []byte) (*MinterConfigEvent, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var event MinterConfigEvent
	if err := rlp.DecodeBytes(data, &event); err != nil {
		return nil, fmt.Errorf("failed to decode minter config event: %w", err)
	}

	return &event, nil
}

// EncodeProposal encodes a Proposal using custom binary format
// Format: [blockNumber(8)] [txHash(32)] [contract(20)] [proposalIDLen(8)] [proposalID]
//
//	[proposer(20)] [actionType(32)] [callDataLen(8)] [callData]
//	[memberVersion(bytes)] [requiredApprovals(4)] [approved(4)] [rejected(4)]
//	[status(1)] [createdAt(8)] [hasExecutedAt(1)] [executedAt(8)?]
func EncodeProposal(proposal *Proposal) ([]byte, error) {
	if proposal == nil {
		return nil, fmt.Errorf("proposal cannot be nil")
	}

	// Encode variable length fields
	proposalIDBytes := []byte{}
	if proposal.ProposalID != nil {
		proposalIDBytes = proposal.ProposalID.Bytes()
	}

	memberVersionBytes := []byte{}
	if proposal.MemberVersion != nil {
		memberVersionBytes = proposal.MemberVersion.Bytes()
	}

	// Calculate total size
	totalSize := 8 + 32 + 20 + 8 + len(proposalIDBytes) + 20 + 32 + 8 + len(proposal.CallData) +
		8 + len(memberVersionBytes) + 4 + 4 + 4 + 1 + 8 + 1
	if proposal.ExecutedAt != nil {
		totalSize += 8
	}

	buf := make([]byte, totalSize)
	offset := 0

	// Write blockNumber
	binary.BigEndian.PutUint64(buf[offset:offset+8], proposal.BlockNumber)
	offset += 8

	// Write txHash
	copy(buf[offset:offset+32], proposal.TxHash[:])
	offset += 32

	// Write contract address
	copy(buf[offset:offset+20], proposal.Contract[:])
	offset += 20

	// Write proposalID length and bytes
	binary.BigEndian.PutUint64(buf[offset:offset+8], uint64(len(proposalIDBytes)))
	offset += 8
	copy(buf[offset:offset+len(proposalIDBytes)], proposalIDBytes)
	offset += len(proposalIDBytes)

	// Write proposer
	copy(buf[offset:offset+20], proposal.Proposer[:])
	offset += 20

	// Write actionType
	copy(buf[offset:offset+32], proposal.ActionType[:])
	offset += 32

	// Write callData length and bytes
	binary.BigEndian.PutUint64(buf[offset:offset+8], uint64(len(proposal.CallData)))
	offset += 8
	copy(buf[offset:offset+len(proposal.CallData)], proposal.CallData)
	offset += len(proposal.CallData)

	// Write memberVersion length and bytes
	binary.BigEndian.PutUint64(buf[offset:offset+8], uint64(len(memberVersionBytes)))
	offset += 8
	copy(buf[offset:offset+len(memberVersionBytes)], memberVersionBytes)
	offset += len(memberVersionBytes)

	// Write requiredApprovals
	binary.BigEndian.PutUint32(buf[offset:offset+4], proposal.RequiredApprovals)
	offset += 4

	// Write approved
	binary.BigEndian.PutUint32(buf[offset:offset+4], proposal.Approved)
	offset += 4

	// Write rejected
	binary.BigEndian.PutUint32(buf[offset:offset+4], proposal.Rejected)
	offset += 4

	// Write status
	buf[offset] = byte(proposal.Status)
	offset++

	// Write createdAt
	binary.BigEndian.PutUint64(buf[offset:offset+8], proposal.CreatedAt)
	offset += 8

	// Write executedAt (optional)
	if proposal.ExecutedAt != nil {
		buf[offset] = 1
		offset++
		binary.BigEndian.PutUint64(buf[offset:offset+8], *proposal.ExecutedAt)
	} else {
		buf[offset] = 0
	}

	return buf, nil
}

// DecodeProposal decodes a Proposal from custom binary format
func DecodeProposal(data []byte) (*Proposal, error) {
	if len(data) < 8+32+20+8+20+32+8+8+4+4+4+1+8+1 {
		return nil, fmt.Errorf("data too short: %d bytes", len(data))
	}

	r := &reader{data: data}
	proposal := &Proposal{}

	proposal.BlockNumber = r.u64()
	copy(proposal.TxHash[:], r.fixed(common.HashLength))
	copy(proposal.Contract[:], r.fixed(common.AddressLength))

	proposalID := r.lenPrefixed("proposalID")
	proposal.ProposalID = new(big.Int).SetBytes(proposalID)

	copy(proposal.Proposer[:], r.fixed(common.AddressLength))
	copy(proposal.ActionType[:], r.fixed(len(proposal.ActionType)))

	if callData := r.lenPrefixed("callData"); len(callData) > 0 {
		proposal.CallData = append([]byte(nil), callData...)
	}

	proposal.MemberVersion = new(big.Int).SetBytes(r.lenPrefixed("memberVersion"))

	proposal.RequiredApprovals = r.u32()
	proposal.Approved = r.u32()
	proposal.Rejected = r.u32()
	proposal.Status = ProposalStatus(r.u8())
	proposal.CreatedAt = r.u64()

	if r.u8() == 1 {
		executedAt := r.u64()
		proposal.ExecutedAt = &executedAt
	}

	if r.err != nil {
		return nil, r.err
	}
	return proposal, nil
}

// EncodeProposalVote encodes a ProposalVote using RLP
func EncodeProposalVote(vote *ProposalVote) ([]byte, error) {
	if vote == nil {
		return nil, fmt.Errorf("vote cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, vote); err != nil {
		return nil, fmt.Errorf("failed to encode proposal vote: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeProposalVote decodes a ProposalVote from RLP
func DecodeProposalVote(data []byte) (*ProposalVote, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var vote ProposalVote
	if err := rlp.DecodeBytes(data, &vote); err != nil {
		return nil, fmt.Errorf("failed to decode proposal vote: %w", err)
	}

	return &vote, nil
}

// EncodeGasTipUpdateEvent encodes a GasTipUpdateEvent using RLP
func EncodeGasTipUpdateEvent(event *GasTipUpdateEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, event); err != nil {
		return nil, fmt.Errorf("failed to encode gas tip update event: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeGasTipUpdateEvent decodes a GasTipUpdateEvent from RLP
func DecodeGasTipUpdateEvent(data []byte) (*GasTipUpdateEvent, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var event GasTipUpdateEvent
	if err := rlp.DecodeBytes(data, &event); err != nil {
		return nil, fmt.Errorf("failed to decode gas tip update event: %w", err)
	}

	return &event, nil
}

// EncodeBlacklistEvent encodes a BlacklistEvent using RLP
func EncodeBlacklistEvent(event *BlacklistEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, event); err != nil {
		return nil, fmt.Errorf("failed to encode blacklist event: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeBlacklistEvent decodes a BlacklistEvent from RLP
func DecodeBlacklistEvent(data []byte) (*BlacklistEvent, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var event BlacklistEvent
	if err := rlp.DecodeBytes(data, &event); err != nil {
		return nil, fmt.Errorf("failed to decode blacklist event: %w", err)
	}

	return &event, nil
}

// EncodeValidatorChangeEvent encodes a ValidatorChangeEvent using custom binary format
// Format: [blockNumber(8)] [txHash(32)] [validator(20)] [actionLen(8)] [action] [hasOldValidator(1)] [oldValidator(20)?] [timestamp(8)]
func EncodeValidatorChangeEvent(event *ValidatorChangeEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	totalSize := 8 + 32 + 20 + 8 + len(event.Action) + 1 + 8
	if event.OldValidator != nil {
		totalSize += 20
	}

	buf := make([]byte, totalSize)
	offset := 0

	// Write blockNumber
	binary.BigEndian.PutUint64(buf[offset:offset+8], event.BlockNumber)
	offset += 8

	// Write txHash
	copy(buf[offset:offset+32], event.TxHash[:])
	offset += 32

	// Write validator
	copy(buf[offset:offset+20], event.Validator[:])
	offset += 20

	// Write action length and string
	binary.BigEndian.PutUint64(buf[offset:offset+8], uint64(len(event.Action)))
	offset += 8
	copy(buf[offset:offset+len(event.Action)], []byte(event.Action))
	offset += len(event.Action)

	// Write oldValidator (optional)
	if event.OldValidator != nil {
		buf[offset] = 1
		offset++
		copy(buf[offset:offset+20], (*event.OldValidator)[:])
		offset += 20
	} else {
		buf[offset] = 0
		offset++
	}

	// Write timestamp
	binary.BigEndian.PutUint64(buf[offset:offset+8], event.Timestamp)

	return buf, nil
}

// DecodeValidatorChangeEvent decodes a ValidatorChangeEvent from custom binary format
func DecodeValidatorChangeEvent(data []byte) (*ValidatorChangeEvent, error) {
	if len(data) < 8+32+20+8+1+8 {
		return nil, fmt.Errorf("data too short: %d bytes", len(data))
	}

	r := &reader{data: data}
	event := &ValidatorChangeEvent{}

	event.BlockNumber = r.u64()
	copy(event.TxHash[:], r.fixed(common.HashLength))
	copy(event.Validator[:], r.fixed(common.AddressLength))
	event.Action = string(r.lenPrefixed("action"))

	if r.u8() == 1 {
		var oldValidator common.Address
		copy(oldValidator[:], r.fixed(common.AddressLength))
		event.OldValidator = &oldValidator
	}

	event.Timestamp = r.u64()

	if r.err != nil {
		return nil, r.err
	}
	return event, nil
}

// EncodeMemberChangeEvent encodes a MemberChangeEvent using custom binary format
// Format: [contract(20)] [blockNumber(8)] [txHash(32)] [member(20)] [actionLen(8)] [action]
//
//	[hasOldMember(1)] [oldMember(20)?] [totalMembers(8)] [newQuorum(4)] [timestamp(8)]
func EncodeMemberChangeEvent(event *MemberChangeEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	totalSize := 20 + 8 + 32 + 20 + 8 + len(event.Action) + 1 + 8 + 4 + 8
	if event.OldMember != nil {
		totalSize += 20
	}

	buf := make([]byte, totalSize)
	offset := 0

	// Write contract
	copy(buf[offset:offset+20], event.Contract[:])
	offset += 20

	// Write blockNumber
	binary.BigEndian.PutUint64(buf[offset:offset+8], event.BlockNumber)
	offset += 8

	// Write txHash
	copy(buf[offset:offset+32], event.TxHash[:])
	offset += 32

	// Write member
	copy(buf[offset:offset+20], event.Member[:])
	offset += 20

	// Write action length and string
	binary.BigEndian.PutUint64(buf[offset:offset+8], uint64(len(event.Action)))
	offset += 8
	copy(buf[offset:offset+len(event.Action)], []byte(event.Action))
	offset += len(event.Action)

	// Write oldMember (optional)
	if event.OldMember != nil {
		buf[offset] = 1
		offset++
		copy(buf[offset:offset+20], (*event.OldMember)[:])
		offset += 20
	} else {
		buf[offset] = 0
		offset++
	}

	// Write totalMembers
	binary.BigEndian.PutUint64(buf[offset:offset+8], event.TotalMembers)
	offset += 8

	// Write newQuorum
	binary.BigEndian.PutUint32(buf[offset:offset+4], event.NewQuorum)
	offset += 4

	// Write timestamp
	binary.BigEndian.PutUint64(buf[offset:offset+8], event.Timestamp)

	return buf, nil
}

// DecodeMemberChangeEvent decodes a MemberChangeEvent from custom binary format
func DecodeMemberChangeEvent(data []byte) (*MemberChangeEvent, error) {
	if len(data) < 20+8+32+20+8+1+8+4+8 {
		return nil, fmt.Errorf("data too short: %d bytes", len(data))
	}

	r := &reader{data: data}
	event := &MemberChangeEvent{}

	copy(event.Contract[:], r.fixed(common.AddressLength))
	event.BlockNumber = r.u64()
	copy(event.TxHash[:], r.fixed(common.HashLength))
	copy(event.Member[:], r.fixed(common.AddressLength))
	event.Action = string(r.lenPrefixed("action"))

	if r.u8() == 1 {
		var oldMember common.Address
		copy(oldMember[:], r.fixed(common.AddressLength))
		event.OldMember = &oldMember
	}

	event.TotalMembers = r.u64()
	event.NewQuorum = r.u32()
	event.Timestamp = r.u64()

	if r.err != nil {
		return nil, r.err
	}
	return event, nil
}

// EncodeEmergencyPauseEvent encodes an EmergencyPauseEvent using RLP
func EncodeEmergencyPauseEvent(event *EmergencyPauseEvent) ([]byte, error) {
	if event == nil {
		return nil, fmt.Errorf("event cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, event); err != nil {
		return nil, fmt.Errorf("failed to encode emergency pause event: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeEmergencyPauseEvent decodes an EmergencyPauseEvent from RLP
func DecodeEmergencyPauseEvent(data []byte) (*EmergencyPauseEvent, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var event EmergencyPauseEvent
	if err := rlp.DecodeBytes(data, &event); err != nil {
		return nil, fmt.Errorf("failed to decode emergency pause event: %w", err)
	}

	return &event, nil
}

// EncodeDepositMintProposal encodes a DepositMintProposal using RLP
func EncodeDepositMintProposal(proposal *DepositMintProposal) ([]byte, error) {
	if proposal == nil {
		return nil, fmt.Errorf("proposal cannot be nil")
	}

	var buf bytes.Buffer
	if err := rlp.Encode(&buf, proposal); err != nil {
		return nil, fmt.Errorf("failed to encode deposit mint proposal: %w", err)
	}

	return buf.Bytes(), nil
}

// DecodeDepositMintProposal decodes a DepositMintProposal from RLP
func DecodeDepositMintProposal(data []byte) (*DepositMintProposal, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("data cannot be empty")
	}

	var proposal DepositMintProposal
	if err := rlp.DecodeBytes(data, &proposal); err != nil {
		return nil, fmt.Errorf("failed to decode deposit mint proposal: %w", err)
	}

	return &proposal, nil
}
