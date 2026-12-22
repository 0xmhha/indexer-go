package wbft

import (
	"io"
	"math/big"

	"github.com/ethereum/go-ethereum/rlp"
)

// AggregatedSealRLP is an aggregated BLS signature in RLP form
// (go-stablenet core/types/istanbul.go).
type AggregatedSealRLP struct {
	Sealers   []byte // Bitmap of validators who signed
	Signature []byte // Aggregated BLS signature (96 bytes)
}

// ExtraRLP is the WBFT extra data of the StableNet layout in RLP form
// (go-stablenet core/types/istanbul.go).
type ExtraRLP struct {
	VanityData        []byte
	RandaoReveal      []byte
	PrevRound         uint32
	PrevPreparedSeal  *AggregatedSealRLP
	PrevCommittedSeal *AggregatedSealRLP
	Round             uint32
	PreparedSeal      *AggregatedSealRLP
	CommittedSeal     *AggregatedSealRLP
	GasTip            *big.Int
	EpochInfo         *EpochInfoRLP
}

// CandidateRLP is a validator candidate in RLP form.
type CandidateRLP struct {
	Addr      []byte // Address as bytes (20 bytes)
	Diligence uint64
}

// EpochInfoRLP is the epoch information in RLP form.
type EpochInfoRLP struct {
	Candidates    []*CandidateRLP
	Validators    []uint32
	BLSPublicKeys [][]byte
}

// EncodeRLP implements rlp.Encoder.
func (as *AggregatedSealRLP) EncodeRLP(w io.Writer) error {
	return rlp.Encode(w, []interface{}{
		as.Sealers,
		as.Signature,
	})
}

// DecodeRLP implements rlp.Decoder.
func (as *AggregatedSealRLP) DecodeRLP(s *rlp.Stream) error {
	var aggregatedSeal struct {
		Sealers   []byte
		Signature []byte
	}

	if err := s.Decode(&aggregatedSeal); err != nil {
		return err
	}
	as.Sealers, as.Signature = aggregatedSeal.Sealers, aggregatedSeal.Signature
	return nil
}

// EncodeRLP implements rlp.Encoder.
func (qst *ExtraRLP) EncodeRLP(w io.Writer) error {
	return rlp.Encode(w, []interface{}{
		qst.VanityData,
		qst.RandaoReveal,
		qst.PrevRound,
		qst.PrevPreparedSeal,
		qst.PrevCommittedSeal,
		qst.Round,
		qst.PreparedSeal,
		qst.CommittedSeal,
		qst.GasTip,
		qst.EpochInfo,
	})
}

// DecodeRLP implements rlp.Decoder.
func (qst *ExtraRLP) DecodeRLP(s *rlp.Stream) error {
	// The rlp:"nil" tags match go-stablenet's WBFTExtra.DecodeRLP. Absent
	// seals and epoch info are encoded as empty lists and decode to nil;
	// without the tags every real header failed to decode and no WBFT data
	// was stored. The tag has no effect on GasTip, because rlp decodes a
	// *big.Int before it looks at pointer tags: an empty gas tip (0x80)
	// decodes to a non-nil zero here, while the GasTip function returns nil
	// for it. An empty list (0xc0) in that place is a decode error.
	var wbftExtra struct {
		VanityData        []byte
		RandaoReveal      []byte
		PrevRound         uint32
		PrevPreparedSeal  *AggregatedSealRLP `rlp:"nil"`
		PrevCommittedSeal *AggregatedSealRLP `rlp:"nil"`
		Round             uint32
		PreparedSeal      *AggregatedSealRLP `rlp:"nil"`
		CommittedSeal     *AggregatedSealRLP `rlp:"nil"`
		GasTip            *big.Int           `rlp:"nil"`
		EpochInfo         *EpochInfoRLP      `rlp:"nil"`
	}

	if err := s.Decode(&wbftExtra); err != nil {
		return err
	}

	qst.VanityData = wbftExtra.VanityData
	qst.RandaoReveal = wbftExtra.RandaoReveal
	qst.PrevRound = wbftExtra.PrevRound
	qst.PrevPreparedSeal = wbftExtra.PrevPreparedSeal
	qst.PrevCommittedSeal = wbftExtra.PrevCommittedSeal
	qst.Round = wbftExtra.Round
	qst.PreparedSeal = wbftExtra.PreparedSeal
	qst.CommittedSeal = wbftExtra.CommittedSeal
	qst.GasTip = wbftExtra.GasTip
	qst.EpochInfo = wbftExtra.EpochInfo

	return nil
}
