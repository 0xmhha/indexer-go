package consensus

import (
	"fmt"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"
)

// parseCharCases pins ParseWBFTExtra for a fixed table of extra data, so
// moving the RLP shapes to the WBFT capability cannot change its results.

func parseCharSeal(b byte) *WBFTAggregatedSealRLP {
	return &WBFTAggregatedSealRLP{Sealers: []byte{b}, Signature: make([]byte, 96)}
}

func parseCharElems(round uint32, tip *big.Int, epoch *EpochInfoRLP) []interface{} {
	return []interface{}{
		[]byte("vanity"), []byte{0x09}, uint32(1),
		parseCharSeal(1), parseCharSeal(3),
		round, parseCharSeal(5), parseCharSeal(7),
		tip, epoch,
	}
}

func parseCharEpoch(addrLen int) *EpochInfoRLP {
	return &EpochInfoRLP{
		Candidates: []*CandidateRLP{
			{Addr: common.HexToAddress("0x01").Bytes()[:addrLen], Diligence: 4},
			{Addr: common.HexToAddress("0x02").Bytes()[:addrLen], Diligence: 6},
		},
		Validators:    []uint32{1, 0},
		BLSPublicKeys: [][]byte{make([]byte, 48), make([]byte, 48)},
	}
}

func parseCharEncode(t testing.TB, v interface{}) []byte {
	t.Helper()
	b, err := rlp.EncodeToBytes(v)
	require.NoError(t, err)
	return b
}

type parseCharCase struct {
	name  string
	extra []byte
}

func parseCharCases(t testing.TB) []parseCharCase {
	tip := big.NewInt(5_000_000_000)
	absent := parseCharElems(2, nil, nil)
	absent[3], absent[4], absent[6], absent[7] = (*WBFTAggregatedSealRLP)(nil), (*WBFTAggregatedSealRLP)(nil), (*WBFTAggregatedSealRLP)(nil), (*WBFTAggregatedSealRLP)(nil)
	return []parseCharCase{
		{"plain", parseCharEncode(t, parseCharElems(2, tip, nil))},
		{"epoch block", parseCharEncode(t, parseCharElems(0, tip, parseCharEpoch(20)))},
		{"bad candidate address", parseCharEncode(t, parseCharElems(0, tip, parseCharEpoch(19)))},
		{"absent seals and tip", parseCharEncode(t, absent)},
		{"nine elements", parseCharEncode(t, parseCharElems(2, tip, nil)[:9])},
		{"eleven elements", parseCharEncode(t, append(parseCharElems(2, tip, nil), []byte{1}))},
		{"empty", nil},
		{"not a list", []byte{0x01}},
	}
}

func parseCharSummary(c parseCharCase) string {
	h := &types.Header{Number: big.NewInt(25), Time: 77, Extra: c.extra}
	e, err := ParseWBFTExtra(h)
	if err != nil {
		// The rlp library appends the Go type name of the decode target
		// ("for struct {...}"), which names the package declaring the seal
		// types; only the text before it is pinned.
		msg := err.Error()
		if i := strings.Index(msg, " for struct"); i >= 0 {
			msg = msg[:i]
		}
		return "error: " + msg
	}
	seal := func(s *WBFTAggregatedSeal) string {
		if s == nil {
			return "nil"
		}
		return fmt.Sprintf("%x/%d", s.Sealers, len(s.Signature))
	}
	out := fmt.Sprintf("n=%d hash=%s randao=%x prev=%d round=%d tip=%v ts=%d seals=%s,%s,%s,%s",
		e.BlockNumber, e.BlockHash.Hex(), e.RandaoReveal, e.PrevRound, e.Round, e.GasTip, e.Timestamp,
		seal(e.PrevPreparedSeal), seal(e.PrevCommittedSeal), seal(e.PreparedSeal), seal(e.CommittedSeal))
	if e.EpochInfo != nil {
		out += fmt.Sprintf(" epoch=%d@%d validators=%v candidates=%v", e.EpochInfo.EpochNumber, e.EpochInfo.BlockNumber, e.EpochInfo.Validators, e.EpochInfo.Candidates)
	}
	return out
}

func TestParseWBFTExtraCharacterization(t *testing.T) {
	if os.Getenv("PRINT_CHARACTERIZATION") != "" {
		for _, c := range parseCharCases(t) {
			fmt.Printf("\t%q: %q,\n", c.name, parseCharSummary(c))
		}
		return
	}
	cases := parseCharCases(t)
	require.Len(t, parseCharWant, len(cases))
	for _, c := range cases {
		require.Equal(t, parseCharWant[c.name], parseCharSummary(c), c.name)
	}
}

// TestParseWBFTExtraBytesMatchesHeader pins that the model-fed parser gives
// the header parser's result for every characterization case, errors included.
func TestParseWBFTExtraBytesMatchesHeader(t *testing.T) {
	for _, c := range parseCharCases(t) {
		h := &types.Header{Number: big.NewInt(25), Time: 77, Extra: c.extra}
		want, wantErr := ParseWBFTExtra(h)
		got, gotErr := ParseWBFTExtraBytes(c.extra, 25, 77, h.Hash())
		require.Equal(t, wantErr, gotErr, c.name)
		require.Equal(t, want, got, c.name)
	}
}

// TestParseWBFTExtraEmptyHeader pins the error for a header without extra
// data and without a number: it is reported, not a nil-number panic.
func TestParseWBFTExtraEmptyHeader(t *testing.T) {
	_, err := ParseWBFTExtra(&types.Header{})
	if err == nil || err.Error() != "header extra data is empty" {
		t.Fatalf("ParseWBFTExtra(empty header) error = %v, want header extra data is empty", err)
	}
}
