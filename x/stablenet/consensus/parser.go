package consensus

import (
	"fmt"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/chains/capabilities/wbft"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
)

// SealerSet represents a bitmap of validators who signed
// This is a simplified version compatible with go-stablenet's SealerSet
type SealerSet []byte

// The RLP shapes of the WBFT extra data live in the WBFT capability; these
// names stay as aliases for the consensus package's users.
type (
	// WBFTAggregatedSealRLP represents an aggregated BLS signature for RLP decoding.
	WBFTAggregatedSealRLP = wbft.AggregatedSealRLP
	// WBFTExtraRLP represents header extradata for WBFT protocol.
	WBFTExtraRLP = wbft.ExtraRLP
	// CandidateRLP represents a validator candidate for RLP decoding.
	CandidateRLP = wbft.CandidateRLP
	// EpochInfoRLP represents epoch information for RLP decoding.
	EpochInfoRLP = wbft.EpochInfoRLP
)

// ParseWBFTExtra parses WBFT Extra field from block header. The result's
// BlockHash is header.Hash(), the go-ethereum header hash, which differs from
// the chain's WBFT block hash; callers holding the model block should use
// ParseWBFTExtraBytes with the model hash instead.
func ParseWBFTExtra(header *types.Header) (*WBFTBlockExtra, error) {
	if header == nil {
		return nil, fmt.Errorf("header cannot be nil")
	}
	if len(header.Extra) == 0 {
		return nil, errEmptyExtra
	}
	return ParseWBFTExtraBytes(header.Extra, header.Number.Uint64(), header.Time, header.Hash())
}

// errEmptyExtra is returned for a header without extra data.
var errEmptyExtra = fmt.Errorf("header extra data is empty")

// ParseWBFTExtraBytes parses the WBFT extra data of the block with the given
// number, timestamp and hash. It reads only those header fields, so callers
// holding the chain-neutral model need no go-ethereum header.
func ParseWBFTExtraBytes(extraData []byte, number, time uint64, hash common.Hash) (*WBFTBlockExtra, error) {
	if len(extraData) == 0 {
		return nil, errEmptyExtra
	}

	// Decode RLP
	wbftExtraRLP := new(WBFTExtraRLP)
	if err := rlp.DecodeBytes(extraData, wbftExtraRLP); err != nil {
		return nil, fmt.Errorf("failed to decode WBFT extra: %w", err)
	}

	// Convert to WBFTBlockExtra
	extra := &WBFTBlockExtra{
		BlockNumber:  number,
		BlockHash:    hash,
		RandaoReveal: wbftExtraRLP.RandaoReveal,
		PrevRound:    wbftExtraRLP.PrevRound,
		Round:        wbftExtraRLP.Round,
		GasTip:       wbftExtraRLP.GasTip,
		Timestamp:    time,
	}

	// Convert PrevPreparedSeal
	if wbftExtraRLP.PrevPreparedSeal != nil {
		extra.PrevPreparedSeal = &WBFTAggregatedSeal{
			Sealers:   wbftExtraRLP.PrevPreparedSeal.Sealers,
			Signature: wbftExtraRLP.PrevPreparedSeal.Signature,
		}
	}

	// Convert PrevCommittedSeal
	if wbftExtraRLP.PrevCommittedSeal != nil {
		extra.PrevCommittedSeal = &WBFTAggregatedSeal{
			Sealers:   wbftExtraRLP.PrevCommittedSeal.Sealers,
			Signature: wbftExtraRLP.PrevCommittedSeal.Signature,
		}
	}

	// Convert PreparedSeal
	if wbftExtraRLP.PreparedSeal != nil {
		extra.PreparedSeal = &WBFTAggregatedSeal{
			Sealers:   wbftExtraRLP.PreparedSeal.Sealers,
			Signature: wbftExtraRLP.PreparedSeal.Signature,
		}
	}

	// Convert CommittedSeal
	if wbftExtraRLP.CommittedSeal != nil {
		extra.CommittedSeal = &WBFTAggregatedSeal{
			Sealers:   wbftExtraRLP.CommittedSeal.Sealers,
			Signature: wbftExtraRLP.CommittedSeal.Signature,
		}
	}

	// Convert EpochInfo
	if wbftExtraRLP.EpochInfo != nil {
		// Calculate epoch number based on block number
		// The chain stores EpochInfo at epoch boundary blocks (e.g., block 10, 20, 30 with epoch length 10)
		// The EpochInfo at block N contains information for epoch N/epochLength
		blockNumber := number
		epochNumber := blockNumber / constants.DefaultEpochLength

		epochInfo := &EpochInfo{
			EpochNumber:   epochNumber,
			BlockNumber:   blockNumber,
			Validators:    wbftExtraRLP.EpochInfo.Validators,
			BLSPublicKeys: wbftExtraRLP.EpochInfo.BLSPublicKeys,
		}

		// Convert candidates
		candidates := make([]Candidate, len(wbftExtraRLP.EpochInfo.Candidates))
		for i, c := range wbftExtraRLP.EpochInfo.Candidates {
			if len(c.Addr) != common.AddressLength {
				return nil, fmt.Errorf("invalid candidate address length: %d", len(c.Addr))
			}
			var addr [common.AddressLength]byte
			copy(addr[:], c.Addr)
			candidates[i] = Candidate{
				Address:   addr,
				Diligence: c.Diligence,
			}
		}
		epochInfo.Candidates = candidates

		extra.EpochInfo = epochInfo
	}

	return extra, nil
}

// ExtractSigners extracts validator addresses from a WBFTAggregatedSeal bitmap
// The Sealers field is a bitmap where each bit represents a validator index
func ExtractSigners(sealers []byte, validators []uint32, candidates []Candidate) ([]common.Address, error) {
	if len(sealers) == 0 {
		return []common.Address{}, nil
	}

	var signers []common.Address

	// Iterate through each bit in the bitmap
	for byteIdx := 0; byteIdx < len(sealers); byteIdx++ {
		for bitIdx := 0; bitIdx < constants.BitsPerByte; bitIdx++ {
			validatorIdx := byteIdx*constants.BitsPerByte + bitIdx

			// Check if this validator index is in the validators list
			if validatorIdx >= len(validators) {
				break
			}

			// Check if the bit is set
			if sealers[byteIdx]&(1<<uint(bitIdx)) != 0 {
				candidateIdx := validators[validatorIdx]
				if int(candidateIdx) >= len(candidates) {
					return nil, fmt.Errorf("invalid candidate index: %d", candidateIdx)
				}
				signers = append(signers, candidates[candidateIdx].Address)
			}
		}
	}

	return signers, nil
}

// EncodeWBFTAggregatedSeal encodes WBFTAggregatedSeal to RLP bytes
func EncodeWBFTAggregatedSeal(seal *WBFTAggregatedSeal) ([]byte, error) {
	if seal == nil {
		return nil, nil
	}

	sealRLP := &WBFTAggregatedSealRLP{
		Sealers:   seal.Sealers,
		Signature: seal.Signature,
	}

	return rlp.EncodeToBytes(sealRLP)
}

// DecodeWBFTAggregatedSeal decodes RLP bytes to WBFTAggregatedSeal
func DecodeWBFTAggregatedSeal(data []byte) (*WBFTAggregatedSeal, error) {
	if len(data) == 0 {
		return nil, nil
	}

	var sealRLP WBFTAggregatedSealRLP
	if err := rlp.DecodeBytes(data, &sealRLP); err != nil {
		return nil, err
	}

	return &WBFTAggregatedSeal{
		Sealers:   sealRLP.Sealers,
		Signature: sealRLP.Signature,
	}, nil
}

// EncodeEpochInfo encodes EpochInfo to RLP bytes
func EncodeEpochInfo(epochInfo *EpochInfo) ([]byte, error) {
	if epochInfo == nil {
		return nil, nil
	}

	candidates := make([]*CandidateRLP, len(epochInfo.Candidates))
	for i, c := range epochInfo.Candidates {
		candidates[i] = &CandidateRLP{
			Addr:      c.Address[:],
			Diligence: c.Diligence,
		}
	}

	epochInfoRLP := &EpochInfoRLP{
		Candidates:    candidates,
		Validators:    epochInfo.Validators,
		BLSPublicKeys: epochInfo.BLSPublicKeys,
	}

	return rlp.EncodeToBytes(epochInfoRLP)
}

// DecodeEpochInfo decodes RLP bytes to EpochInfo
func DecodeEpochInfo(data []byte) (*EpochInfo, error) {
	if len(data) == 0 {
		return nil, nil
	}

	var epochInfoRLP EpochInfoRLP
	if err := rlp.DecodeBytes(data, &epochInfoRLP); err != nil {
		return nil, err
	}

	candidates := make([]Candidate, len(epochInfoRLP.Candidates))
	for i, c := range epochInfoRLP.Candidates {
		if len(c.Addr) != common.AddressLength {
			return nil, fmt.Errorf("invalid candidate address length: %d", len(c.Addr))
		}
		var addr common.Address
		copy(addr[:], c.Addr)
		candidates[i] = Candidate{
			Address:   addr,
			Diligence: c.Diligence,
		}
	}

	return &EpochInfo{
		Candidates:    candidates,
		Validators:    epochInfoRLP.Validators,
		BLSPublicKeys: epochInfoRLP.BLSPublicKeys,
	}, nil
}
