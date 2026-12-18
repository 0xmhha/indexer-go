package stablenet_test

import (
	"fmt"
	"math/big"
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/x/stablenet"
)

// The WBFT extra data is a 10-element RLP list (go-stablenet layout):
// [vanity, randao, prevRound, prevPrepared, prevCommitted, round, prepared,
// committed, gasTip, epochInfo]. These tests pin what HeaderHash,
// HeaderGasTip and ExtraEpochInfo return for a fixed table of inputs, so a
// change of the shared splitting code cannot alter them unnoticed.

type charSeal struct {
	Sealers   []byte
	Signature []byte
}

type charCandidate struct {
	Addr      common.Address
	Diligence uint64
}

type charEpoch struct {
	Candidates    []*charCandidate
	Validators    []uint32
	BLSPublicKeys [][]byte
}

func charSealOf(b byte) *charSeal {
	return &charSeal{Sealers: []byte{b}, Signature: make([]byte, 96)}
}

func charEpochOf() *charEpoch {
	return &charEpoch{
		Candidates: []*charCandidate{
			{Addr: common.HexToAddress("0x01"), Diligence: 7},
			{Addr: common.HexToAddress("0x02"), Diligence: 9},
		},
		Validators:    []uint32{0, 1},
		BLSPublicKeys: [][]byte{make([]byte, 48), make([]byte, 48)},
	}
}

// charElems returns the ten elements of a StableNet extra with the given
// round, seals, gas tip and epoch info.
func charElems(round uint32, seal byte, tip *big.Int, epoch *charEpoch) []interface{} {
	return []interface{}{
		[]byte("vanity-0123456789"), []byte{}, uint32(1),
		charSealOf(0x03), charSealOf(0x05),
		round, charSealOf(seal), charSealOf(seal + 1),
		tip, epoch,
	}
}

func charEncode(t testing.TB, v interface{}) []byte {
	t.Helper()
	b, err := rlp.EncodeToBytes(v)
	require.NoError(t, err)
	return b
}

// charRaw encodes the list with one element replaced by raw bytes.
func charRaw(t testing.TB, elems []interface{}, idx int, raw []byte) []byte {
	t.Helper()
	out := make([]interface{}, len(elems))
	copy(out, elems)
	out[idx] = rlp.RawValue(raw)
	return charEncode(t, out)
}

type charCase struct {
	name  string
	extra []byte
}

func charCases(t testing.TB) []charCase {
	tip := big.NewInt(5_000_000_000)
	full := charElems(2, 0x10, tip, nil)
	return []charCase{
		{"plain", charEncode(t, full)},
		{"other seals and round", charEncode(t, charElems(9, 0x40, tip, nil))},
		{"epoch block", charEncode(t, charElems(0, 0x10, tip, charEpochOf()))},
		{"nil gas tip", charEncode(t, charElems(0, 0x10, nil, nil))},
		{"zero gas tip", charEncode(t, charElems(0, 0x10, new(big.Int), nil))},
		{"gas tip bytes", charRaw(t, full, 8, []byte{0x82, 0x01, 0x02})},
		{"gas tip leading zero", charRaw(t, full, 8, []byte{0x82, 0x00, 0x01})},
		{"gas tip is a list", charRaw(t, full, 8, []byte{0xc1, 0x01})},
		{"epoch absent as 0x80", charRaw(t, full, 9, []byte{0x80})},
		{"epoch malformed", charRaw(t, full, 9, []byte{0xc1, 0x01})},
		{"nine elements", charEncode(t, full[:9])},
		{"eleven elements", charEncode(t, append(append([]interface{}{}, full...), []byte{1}))},
		{"empty list", charEncode(t, []interface{}{})},
		{"empty bytes", nil},
		{"not a list", []byte{0x01}},
		{"truncated", charEncode(t, full)[:20]},
		{"trailing bytes", append(charEncode(t, full), 0x00)},
	}
}

func charHeader(extra []byte, difficulty *big.Int) *types.Header {
	return &types.Header{
		ParentHash: common.HexToHash("0xaa"),
		Number:     big.NewInt(42),
		GasLimit:   30_000_000,
		Time:       1_700_000_000,
		Difficulty: difficulty,
		Extra:      extra,
	}
}

func charSummary(c charCase) string {
	var b []byte
	b = fmt.Appendf(b, "hash1=%s", stablenet.HeaderHash(charHeader(c.extra, big.NewInt(1))).Hex())
	b = fmt.Appendf(b, " hash2=%s", stablenet.HeaderHash(charHeader(c.extra, big.NewInt(2))).Hex())
	b = fmt.Appendf(b, " hashNil=%s", stablenet.HeaderHash(charHeader(c.extra, nil)).Hex())
	if tip := stablenet.HeaderGasTip(c.extra); tip == nil {
		b = append(b, " tip=nil"...)
	} else {
		b = fmt.Appendf(b, " tip=%s", tip)
	}
	info, err := stablenet.ExtraEpochInfo(c.extra)
	switch {
	case err != nil:
		b = fmt.Appendf(b, " epoch=error:%v", err)
	case info == nil:
		b = append(b, " epoch=nil"...)
	default:
		b = fmt.Appendf(b, " epoch=%d candidates, validators %v", len(info.Candidates), info.Validators)
	}
	return string(b)
}

func TestWBFTExtraCharacterization(t *testing.T) {
	if os.Getenv("PRINT_CHARACTERIZATION") != "" {
		for _, c := range charCases(t) {
			fmt.Printf("\t%q: %q,\n", c.name, charSummary(c))
		}
		return
	}
	for _, c := range charCases(t) {
		want, ok := charWant[c.name]
		require.True(t, ok, "missing expectation for %q", c.name)
		require.Equal(t, want, charSummary(c), c.name)
	}
	require.Len(t, charWant, len(charCases(t)))
}

// TestWBFTHashIgnoresSeals: a WBFT header hash does not depend on the round
// or the current seals, but does depend on the gas tip.
func TestWBFTHashIgnoresSeals(t *testing.T) {
	tip := big.NewInt(5_000_000_000)
	a := stablenet.HeaderHash(charHeader(charEncode(t, charElems(2, 0x10, tip, nil)), big.NewInt(1)))
	b := stablenet.HeaderHash(charHeader(charEncode(t, charElems(9, 0x40, tip, nil)), big.NewInt(1)))
	c := stablenet.HeaderHash(charHeader(charEncode(t, charElems(2, 0x10, big.NewInt(1), nil)), big.NewInt(1)))
	require.Equal(t, a, b)
	require.NotEqual(t, a, c)
}
