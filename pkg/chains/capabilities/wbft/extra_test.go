package wbft_test

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains/capabilities/wbft"
)

// The Standard vectors are synthetic: they are built from the go-wbft struct
// definition (core/types/istanbul.go, 9 fields), not taken from a go-wbft
// block. No real go-wbft block has been checked against the layout.

func seal(b byte) *wbft.AggregatedSealRLP {
	return &wbft.AggregatedSealRLP{Sealers: []byte{b}, Signature: make([]byte, 96)}
}

func epoch() *wbft.EpochInfoRLP {
	return &wbft.EpochInfoRLP{
		Candidates:    []*wbft.CandidateRLP{{Addr: common.HexToAddress("0x01").Bytes(), Diligence: 3}},
		Validators:    []uint32{0},
		BLSPublicKeys: [][]byte{make([]byte, 48)},
	}
}

// elems returns the elements of a layout's extra data.
func elems(l wbft.Layout, round uint32, sealByte byte, tip *big.Int, info *wbft.EpochInfoRLP) []interface{} {
	out := []interface{}{
		[]byte("vanity"), []byte{}, uint32(1), seal(1), seal(3),
		round, seal(sealByte), seal(sealByte + 1),
	}
	if l.HasGasTip() {
		out = append(out, tip)
	}
	return append(out, info)
}

func encode(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := rlp.EncodeToBytes(v)
	require.NoError(t, err)
	return b
}

func header(extra []byte, difficulty int64) *types.Header {
	return &types.Header{Number: big.NewInt(7), Difficulty: big.NewInt(difficulty), Extra: extra}
}

func TestLayoutElements(t *testing.T) {
	require.Equal(t, 9, wbft.Standard.Elements())
	require.Equal(t, 10, wbft.StableNet.Elements())
	var zero wbft.Layout
	require.Equal(t, zero, wbft.Standard)
}

func TestSplitExtraChecksLayout(t *testing.T) {
	for _, tc := range []struct {
		name string
		l    wbft.Layout
		n    int
	}{{"standard", wbft.Standard, 9}, {"stablenet", wbft.StableNet, 10}} {
		t.Run(tc.name, func(t *testing.T) {
			extra := encode(t, elems(tc.l, 2, 5, big.NewInt(9), nil))
			got, err := wbft.SplitExtra(extra, tc.l)
			require.NoError(t, err)
			require.Len(t, got, tc.n)

			other := wbft.Standard
			if !tc.l.HasGasTip() {
				other = wbft.StableNet
			}
			_, err = wbft.SplitExtra(extra, other)
			require.Error(t, err, "the other layout must not accept this list")
		})
	}
	_, err := wbft.SplitExtra(nil, wbft.StableNet)
	require.Error(t, err)
	_, err = wbft.SplitExtra([]byte{0x01}, wbft.Standard)
	require.Error(t, err)
}

func TestHeaderHashIgnoresRoundAndSealsInBothLayouts(t *testing.T) {
	for _, l := range []wbft.Layout{wbft.Standard, wbft.StableNet} {
		a := wbft.HeaderHash(header(encode(t, elems(l, 2, 0x10, big.NewInt(5), nil)), 1), l)
		b := wbft.HeaderHash(header(encode(t, elems(l, 9, 0x40, big.NewInt(5), nil)), 1), l)
		require.Equal(t, a, b, "layout %+v", l)

		// A header the layout does not describe hashes by the plain rule.
		mismatched := header(encode(t, elems(l, 2, 0x10, big.NewInt(5), nil)), 1)
		other := wbft.StableNet
		if l.HasGasTip() {
			other = wbft.Standard
		}
		require.Equal(t, mismatched.Hash(), wbft.HeaderHash(mismatched, other))

		// Difficulty other than 1 uses the plain rule.
		plain := header(encode(t, elems(l, 2, 0x10, big.NewInt(5), nil)), 2)
		require.Equal(t, plain.Hash(), wbft.HeaderHash(plain, l))
	}
	require.Equal(t, (&types.Header{Number: big.NewInt(1)}).Hash(),
		wbft.HeaderHash(&types.Header{Number: big.NewInt(1)}, wbft.StableNet), "nil difficulty")
}

func TestGasTipDependsOnLayout(t *testing.T) {
	tip := big.NewInt(5_000_000_000)
	require.Equal(t, tip, wbft.GasTip(encode(t, elems(wbft.StableNet, 0, 1, tip, nil)), wbft.StableNet))
	// Zero and an unset value are both encoded as the empty string, which
	// go-stablenet decodes into a zero tip.
	for _, zero := range []*big.Int{nil, new(big.Int)} {
		got := wbft.GasTip(encode(t, elems(wbft.StableNet, 0, 1, zero, nil)), wbft.StableNet)
		require.NotNil(t, got, "an empty tip is a zero tip")
		require.Zero(t, got.Sign())
	}
	// The Standard layout has no gas tip, whatever the list holds.
	require.Nil(t, wbft.GasTip(encode(t, elems(wbft.Standard, 0, 1, nil, nil)), wbft.Standard))
	require.Nil(t, wbft.GasTip(encode(t, elems(wbft.StableNet, 0, 1, tip, nil)), wbft.Standard))
}

func TestEpochInfoPositionDependsOnLayout(t *testing.T) {
	for _, l := range []wbft.Layout{wbft.Standard, wbft.StableNet} {
		require.Nil(t, wbft.EpochInfo(encode(t, elems(l, 0, 1, big.NewInt(1), nil)), l), "layout %+v: not an epoch block", l)

		raw := wbft.EpochInfo(encode(t, elems(l, 0, 1, big.NewInt(1), epoch())), l)
		require.NotNil(t, raw)
		var got wbft.EpochInfoRLP
		require.NoError(t, rlp.DecodeBytes(raw, &got))
		require.Equal(t, uint64(3), got.Candidates[0].Diligence)
	}
	require.Nil(t, wbft.EpochInfo(nil, wbft.StableNet))
}

func TestExtraRLPRoundTrip(t *testing.T) {
	in := &wbft.ExtraRLP{
		VanityData: []byte("v"), RandaoReveal: []byte{}, PrevRound: 4,
		PrevPreparedSeal: seal(1), PrevCommittedSeal: seal(2), Round: 6,
		PreparedSeal: seal(3), CommittedSeal: seal(4),
		GasTip: big.NewInt(8), EpochInfo: epoch(),
	}
	enc := encode(t, in)
	var out wbft.ExtraRLP
	require.NoError(t, rlp.DecodeBytes(enc, &out))
	require.Equal(t, in, &out)
	require.Equal(t, enc, encode(t, &out))

	// The typed shape is the StableNet layout.
	got, err := wbft.SplitExtra(enc, wbft.StableNet)
	require.NoError(t, err)
	require.Len(t, got, wbft.StableNet.Elements())
}

func TestFilteredExtraForRound(t *testing.T) {
	for _, l := range []wbft.Layout{wbft.Standard, wbft.StableNet} {
		extra := encode(t, elems(l, 4, 0x10, big.NewInt(5), epoch()))
		zero, err := wbft.FilteredExtra(extra, l)
		require.NoError(t, err)
		same, err := wbft.FilteredExtraForRound(extra, l, 0)
		require.NoError(t, err)
		require.Equal(t, zero, same)

		// Round 4 is what the header already carries; only the seals go.
		kept, err := wbft.FilteredExtraForRound(extra, l, 4)
		require.NoError(t, err)
		want := elems(l, 4, 0x10, big.NewInt(5), epoch())
		want[6], want[7] = (*wbft.AggregatedSealRLP)(nil), (*wbft.AggregatedSealRLP)(nil)
		require.Equal(t, encode(t, want), kept)

		_, err = wbft.FilteredExtraForRound([]byte{0x01}, l, 4)
		require.Error(t, err)
	}
}
