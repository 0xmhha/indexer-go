package systemcontracts

import (
	"encoding/binary"
	"math/big"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

// decoderCase is one custom binary codec under test with a valid sample and
// the offsets of its length-prefixed fields.
type decoderCase struct {
	name       string
	encoded    []byte
	lenOffsets []int
	decode     func([]byte) error
}

func boundsCases(t testing.TB) []decoderCase {
	t.Helper()
	old := common.HexToAddress("0x00000000000000000000000000000000000000aa")
	executed := uint64(77)

	proposal, err := EncodeProposal(&Proposal{
		BlockNumber:       10,
		TxHash:            common.HexToHash("0x01"),
		Contract:          common.HexToAddress("0x02"),
		ProposalID:        big.NewInt(5),
		Proposer:          common.HexToAddress("0x03"),
		CallData:          []byte{1, 2, 3, 4},
		MemberVersion:     big.NewInt(9),
		RequiredApprovals: 2,
		Approved:          1,
		Rejected:          0,
		Status:            1,
		CreatedAt:         100,
		ExecutedAt:        &executed,
	})
	require.NoError(t, err)

	validator, err := EncodeValidatorChangeEvent(&ValidatorChangeEvent{
		BlockNumber:  10,
		TxHash:       common.HexToHash("0x01"),
		Validator:    common.HexToAddress("0x02"),
		Action:       "changed",
		OldValidator: &old,
		Timestamp:    5,
	})
	require.NoError(t, err)

	member, err := EncodeMemberChangeEvent(&MemberChangeEvent{
		Contract:     common.HexToAddress("0x01"),
		BlockNumber:  10,
		TxHash:       common.HexToHash("0x02"),
		Member:       common.HexToAddress("0x03"),
		Action:       "changed",
		OldMember:    &old,
		TotalMembers: 4,
		NewQuorum:    3,
		Timestamp:    5,
	})
	require.NoError(t, err)

	// Proposal layout: header 8+32+20, id len(8)+id(1), proposer 20,
	// action type 32, callData len(8)+4, memberVersion len(8)+1, ...
	pidLen := 8 + 32 + 20
	callLen := pidLen + 8 + 1 + 20 + 32
	verLen := callLen + 8 + 4

	return []decoderCase{
		{"proposal", proposal, []int{pidLen, callLen, verLen}, func(b []byte) error { _, err := DecodeProposal(b); return err }},
		{"validator", validator, []int{8 + 32 + 20}, func(b []byte) error { _, err := DecodeValidatorChangeEvent(b); return err }},
		{"member", member, []int{20 + 8 + 32 + 20}, func(b []byte) error { _, err := DecodeMemberChangeEvent(b); return err }},
	}
}

func TestDecodersAcceptValidRoundTrip(t *testing.T) {
	for _, tc := range boundsCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, tc.decode(tc.encoded))
		})
	}
}

func TestDecodersNeverPanicOnTruncation(t *testing.T) {
	for _, tc := range boundsCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			for n := 0; n < len(tc.encoded); n++ {
				prefix := tc.encoded[:n]
				require.NotPanics(t, func() { _ = tc.decode(prefix) }, "prefix length %d", n)
				// A strict prefix drops required trailing fields.
				require.Error(t, tc.decode(prefix), "prefix length %d", n)
			}
		})
	}
}

func TestDecodersRejectHugeLengthFields(t *testing.T) {
	for _, tc := range boundsCases(t) {
		for _, off := range tc.lenOffsets {
			values := []uint64{
				^uint64(0),
				1 << 63,
				1 << 32,
				uint64(len(tc.encoded)) + 1,
			}
			for _, v := range values {
				mutated := append([]byte(nil), tc.encoded...)
				binary.BigEndian.PutUint64(mutated[off:off+8], v)
				start := time.Now()
				require.NotPanics(t, func() {
					require.Error(t, tc.decode(mutated), "%s offset %d value %d", tc.name, off, v)
				})
				require.Less(t, time.Since(start), 100*time.Millisecond)
			}
		}
	}
}

// TestDecodersAcceptTrailingData pins the current behaviour: bytes after the
// last field are ignored.
func TestDecodersAcceptTrailingData(t *testing.T) {
	for _, tc := range boundsCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			extended := append(append([]byte(nil), tc.encoded...), 0xde, 0xad)
			require.NoError(t, tc.decode(extended))
		})
	}
}

func FuzzDecodeSystemContractCodec(f *testing.F) {
	for _, tc := range boundsCases(f) {
		f.Add(tc.encoded)
		for n := 0; n < len(tc.encoded); n += 7 {
			f.Add(tc.encoded[:n])
		}
		for _, off := range tc.lenOffsets {
			mutated := append([]byte(nil), tc.encoded...)
			binary.BigEndian.PutUint64(mutated[off:off+8], ^uint64(0))
			f.Add(mutated)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecodeProposal(data)
		_, _ = DecodeValidatorChangeEvent(data)
		_, _ = DecodeMemberChangeEvent(data)
	})
}
