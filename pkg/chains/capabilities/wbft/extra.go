package wbft

import (
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
)

// rlpEmptyList is an absent (nil) seal.
var rlpEmptyList = []byte{0xc0}

// SplitExtra decodes extra as the element list of layout l and returns the
// elements as raw RLP values. It fails when extra is not an RLP list or does
// not have exactly the layout's number of elements.
func SplitExtra(extra []byte, l Layout) ([]rlp.RawValue, error) {
	var elems []rlp.RawValue
	if err := rlp.DecodeBytes(extra, &elems); err != nil {
		return nil, fmt.Errorf("decode WBFT extra: %w", err)
	}
	if len(elems) != l.Elements() {
		return nil, fmt.Errorf("WBFT extra has %d elements, want %d", len(elems), l.Elements())
	}
	return elems, nil
}

// FilteredExtra re-encodes the extra data with preparedSeal and committedSeal
// cleared and round reset to 0, keeping every other element byte for byte.
func FilteredExtra(extra []byte, l Layout) ([]byte, error) {
	return FilteredExtraForRound(extra, l, 0)
}

// FilteredExtraForRound is FilteredExtra with the round set to round instead
// of 0. A seal signs the header filtered this way with the round it was
// produced in.
func FilteredExtraForRound(extra []byte, l Layout, round uint32) ([]byte, error) {
	elems, err := SplitExtra(extra, l)
	if err != nil {
		return nil, err
	}
	encodedRound, err := rlp.EncodeToBytes(round)
	if err != nil {
		return nil, fmt.Errorf("encode WBFT round: %w", err)
	}
	elems[indexRound] = encodedRound
	elems[indexPreparedSeal] = rlpEmptyList
	elems[indexCommittedSeal] = rlpEmptyList
	return rlp.EncodeToBytes(elems)
}

// HeaderHash computes a WBFT block hash. Headers of difficulty 1 hash with
// the current round's seals removed and the round set to 0, so the hash
// identifies the block independently of who signed it and in which round.
// Other headers use the plain Ethereum rule, and so does a header whose
// extra data is not a WBFT list of layout l; a mismatch with the reported
// hash is then reported by the profile.
func HeaderHash(h *types.Header, l Layout) common.Hash {
	if h.Difficulty == nil || !h.Difficulty.IsUint64() || h.Difficulty.Uint64() != 1 {
		return h.Hash()
	}
	filtered, err := FilteredExtra(h.Extra, l)
	if err != nil {
		return h.Hash()
	}
	cp := types.CopyHeader(h)
	cp.Extra = filtered
	return cp.Hash()
}

// GasTip returns the gas tip in WBFT extra data, or nil if the extra data is
// not a list of layout l, the layout has no gas tip, or the tip is empty or
// malformed. An empty value (0x80) is no tip here, not a zero tip; decoding
// into ExtraRLP gives a zero tip for the same bytes.
func GasTip(extra []byte, l Layout) *big.Int {
	if !l.HasGasTip() {
		return nil
	}
	elems, err := SplitExtra(extra, l)
	if err != nil {
		return nil
	}
	if raw := elems[indexGasTip]; len(raw) == 1 && raw[0] == 0x80 {
		return nil
	}
	tip := new(big.Int)
	if err := rlp.DecodeBytes(elems[indexGasTip], tip); err != nil {
		return nil
	}
	return tip
}

// EpochInfo returns the raw epoch info element of WBFT extra data. It is nil
// when the extra data is not a list of layout l and for blocks that are not
// epoch blocks (an empty list or an empty value).
func EpochInfo(extra []byte, l Layout) rlp.RawValue {
	elems, err := SplitExtra(extra, l)
	if err != nil {
		return nil
	}
	raw := elems[l.epochInfoIndex()]
	if len(raw) == 1 && (raw[0] == 0xc0 || raw[0] == 0x80) {
		return nil
	}
	return raw
}
