package api

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// blockSource reads the block of a record's height.
type blockSource interface {
	GetBlock(ctx context.Context, height uint64) (*model.Block, error)
}

// timedReader answers records stored without a time, as earlier versions
// wrote them, with the time of their block. It reads the blocks of a result
// together, only when a record needs it, and writes nothing; a record whose
// block is not stored keeps 0.
type timedReader struct {
	sc.SystemContractReader
	blocks blockSource
}

// withTimes fills the records of a read that have no time. at returns a
// record's height and time.
func withTimes[T any](ctx context.Context, blocks blockSource, records []T, err error, at func(T) (uint64, *uint64)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	var heights []uint64
	for _, record := range records {
		if height, t := at(record); *t == 0 {
			heights = append(heights, height)
		}
	}
	if len(heights) == 0 {
		return records, nil
	}
	slices.Sort(heights)
	times, err := readBlockTimes(ctx, blocks, slices.Compact(heights))
	if err != nil {
		return nil, fmt.Errorf("failed to read block times: %w", err)
	}
	for _, record := range records {
		if height, t := at(record); *t == 0 {
			*t = times[height]
		}
	}
	return records, nil
}

// readBlockTimes returns the time of each stored block among heights, which
// are distinct.
func readBlockTimes(ctx context.Context, blocks blockSource, heights []uint64) (map[uint64]uint64, error) {
	times := make(map[uint64]uint64, len(heights))
	if reader, ok := blocks.(port.BlockTimeReader); ok {
		for chunk := range slices.Chunk(heights, port.MaxBlockTimeHeights) {
			got, err := reader.GetBlockTimes(ctx, chunk)
			if err != nil {
				return nil, err
			}
			maps.Copy(times, got)
		}
		return times, nil
	}
	for _, height := range heights {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		block, err := blocks.GetBlock(ctx, height)
		if errors.Is(err, port.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		times[height] = block.Time
	}
	return times, nil
}

func mintTime(e *sc.MintEvent) (uint64, *uint64) { return e.BlockNumber, &e.Timestamp }
func burnTime(e *sc.BurnEvent) (uint64, *uint64) { return e.BlockNumber, &e.Timestamp }
func minterConfigTime(e *sc.MinterConfigEvent) (uint64, *uint64) {
	return e.BlockNumber, &e.Timestamp
}
func proposalTime(p *sc.Proposal) (uint64, *uint64)        { return p.BlockNumber, &p.CreatedAt }
func voteTime(v *sc.ProposalVote) (uint64, *uint64)        { return v.BlockNumber, &v.Timestamp }
func gasTipTime(e *sc.GasTipUpdateEvent) (uint64, *uint64) { return e.BlockNumber, &e.Timestamp }
func blacklistTime(e *sc.BlacklistEvent) (uint64, *uint64) { return e.BlockNumber, &e.Timestamp }
func validatorTime(e *sc.ValidatorChangeEvent) (uint64, *uint64) {
	return e.BlockNumber, &e.Timestamp
}
func memberTime(e *sc.MemberChangeEvent) (uint64, *uint64)  { return e.BlockNumber, &e.Timestamp }
func pauseTime(e *sc.EmergencyPauseEvent) (uint64, *uint64) { return e.BlockNumber, &e.Timestamp }
func depositTime(p *sc.DepositMintProposal) (uint64, *uint64) {
	return p.BlockNumber, &p.Timestamp
}
func maxProposalsTime(e *sc.MaxProposalsUpdateEvent) (uint64, *uint64) {
	return e.BlockNumber, &e.Timestamp
}
func skippedTime(e *sc.ProposalExecutionSkippedEvent) (uint64, *uint64) {
	return e.BlockNumber, &e.Timestamp
}

func (r timedReader) GetMintEvents(ctx context.Context, fromBlock, toBlock uint64, minter common.Address, limit, offset int) ([]*sc.MintEvent, error) {
	records, err := r.SystemContractReader.GetMintEvents(ctx, fromBlock, toBlock, minter, limit, offset)
	return withTimes(ctx, r.blocks, records, err, mintTime)
}

func (r timedReader) GetBurnEvents(ctx context.Context, fromBlock, toBlock uint64, burner common.Address, limit, offset int) ([]*sc.BurnEvent, error) {
	records, err := r.SystemContractReader.GetBurnEvents(ctx, fromBlock, toBlock, burner, limit, offset)
	return withTimes(ctx, r.blocks, records, err, burnTime)
}

func (r timedReader) GetBurnHistory(ctx context.Context, fromBlock, toBlock uint64, user common.Address) ([]*sc.BurnEvent, error) {
	records, err := r.SystemContractReader.GetBurnHistory(ctx, fromBlock, toBlock, user)
	return withTimes(ctx, r.blocks, records, err, burnTime)
}

func (r timedReader) GetMinterHistory(ctx context.Context, minter common.Address) ([]*sc.MinterConfigEvent, error) {
	records, err := r.SystemContractReader.GetMinterHistory(ctx, minter)
	return withTimes(ctx, r.blocks, records, err, minterConfigTime)
}

func (r timedReader) GetMinterConfigHistory(ctx context.Context, fromBlock, toBlock uint64) ([]*sc.MinterConfigEvent, error) {
	records, err := r.SystemContractReader.GetMinterConfigHistory(ctx, fromBlock, toBlock)
	return withTimes(ctx, r.blocks, records, err, minterConfigTime)
}

func (r timedReader) GetProposals(ctx context.Context, filter sc.ProposalFilter, limit, offset int) ([]*sc.Proposal, error) {
	records, err := r.SystemContractReader.GetProposals(ctx, filter, limit, offset)
	return withTimes(ctx, r.blocks, records, err, proposalTime)
}

func (r timedReader) GetProposalById(ctx context.Context, contract common.Address, proposalID *big.Int) (*sc.Proposal, error) {
	proposal, err := r.SystemContractReader.GetProposalById(ctx, contract, proposalID)
	if err != nil || proposal == nil {
		return nil, err
	}
	if _, err := withTimes(ctx, r.blocks, []*sc.Proposal{proposal}, nil, proposalTime); err != nil {
		return nil, err
	}
	return proposal, nil
}

func (r timedReader) GetProposalVotes(ctx context.Context, contract common.Address, proposalID *big.Int) ([]*sc.ProposalVote, error) {
	records, err := r.SystemContractReader.GetProposalVotes(ctx, contract, proposalID)
	return withTimes(ctx, r.blocks, records, err, voteTime)
}

func (r timedReader) GetGasTipHistory(ctx context.Context, fromBlock, toBlock uint64) ([]*sc.GasTipUpdateEvent, error) {
	records, err := r.SystemContractReader.GetGasTipHistory(ctx, fromBlock, toBlock)
	return withTimes(ctx, r.blocks, records, err, gasTipTime)
}

func (r timedReader) GetBlacklistHistory(ctx context.Context, address common.Address) ([]*sc.BlacklistEvent, error) {
	records, err := r.SystemContractReader.GetBlacklistHistory(ctx, address)
	return withTimes(ctx, r.blocks, records, err, blacklistTime)
}

func (r timedReader) GetValidatorHistory(ctx context.Context, validator common.Address) ([]*sc.ValidatorChangeEvent, error) {
	records, err := r.SystemContractReader.GetValidatorHistory(ctx, validator)
	return withTimes(ctx, r.blocks, records, err, validatorTime)
}

func (r timedReader) GetMemberHistory(ctx context.Context, contract common.Address) ([]*sc.MemberChangeEvent, error) {
	records, err := r.SystemContractReader.GetMemberHistory(ctx, contract)
	return withTimes(ctx, r.blocks, records, err, memberTime)
}

func (r timedReader) GetEmergencyPauseHistory(ctx context.Context, contract common.Address) ([]*sc.EmergencyPauseEvent, error) {
	records, err := r.SystemContractReader.GetEmergencyPauseHistory(ctx, contract)
	return withTimes(ctx, r.blocks, records, err, pauseTime)
}

func (r timedReader) GetDepositMintProposals(ctx context.Context, fromBlock, toBlock uint64, status sc.ProposalStatus) ([]*sc.DepositMintProposal, error) {
	records, err := r.SystemContractReader.GetDepositMintProposals(ctx, fromBlock, toBlock, status)
	return withTimes(ctx, r.blocks, records, err, depositTime)
}

func (r timedReader) GetMaxProposalsUpdateHistory(ctx context.Context, contract common.Address) ([]*sc.MaxProposalsUpdateEvent, error) {
	records, err := r.SystemContractReader.GetMaxProposalsUpdateHistory(ctx, contract)
	return withTimes(ctx, r.blocks, records, err, maxProposalsTime)
}

func (r timedReader) GetProposalExecutionSkippedEvents(ctx context.Context, contract common.Address, proposalID *big.Int) ([]*sc.ProposalExecutionSkippedEvent, error) {
	records, err := r.SystemContractReader.GetProposalExecutionSkippedEvents(ctx, contract, proposalID)
	return withTimes(ctx, r.blocks, records, err, skippedTime)
}
