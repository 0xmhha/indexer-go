package systemcontracts

import (
	"context"
	"time"
)

// ForBlock returns a parser for the logs of a block with the given time, in
// Unix seconds: the records it stores and the events it publishes carry that
// time. The logs alone do not tell it.
func (p *SystemContractEventParser) ForBlock(blockTime uint64) *SystemContractEventParser {
	q := *p
	q.storage = timedWriter{SystemContractWriter: p.storage, blockTime: blockTime}
	q.eventTime = time.Unix(int64(blockTime), 0) //nolint:gosec // a block time in seconds
	return &q
}

// timedWriter sets the block time of every record before it is written.
type timedWriter struct {
	SystemContractWriter
	blockTime uint64
}

func (w timedWriter) StoreMintEvent(ctx context.Context, e *MintEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreMintEvent(ctx, e)
}

func (w timedWriter) StoreBurnEvent(ctx context.Context, e *BurnEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreBurnEvent(ctx, e)
}

func (w timedWriter) StoreMinterConfigEvent(ctx context.Context, e *MinterConfigEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreMinterConfigEvent(ctx, e)
}

func (w timedWriter) StoreProposal(ctx context.Context, p *Proposal) error {
	p.CreatedAt = w.blockTime
	return w.SystemContractWriter.StoreProposal(ctx, p)
}

func (w timedWriter) StoreProposalVote(ctx context.Context, v *ProposalVote) error {
	v.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreProposalVote(ctx, v)
}

func (w timedWriter) StoreGasTipUpdateEvent(ctx context.Context, e *GasTipUpdateEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreGasTipUpdateEvent(ctx, e)
}

func (w timedWriter) StoreBlacklistEvent(ctx context.Context, e *BlacklistEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreBlacklistEvent(ctx, e)
}

func (w timedWriter) StoreValidatorChangeEvent(ctx context.Context, e *ValidatorChangeEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreValidatorChangeEvent(ctx, e)
}

func (w timedWriter) StoreMemberChangeEvent(ctx context.Context, e *MemberChangeEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreMemberChangeEvent(ctx, e)
}

func (w timedWriter) StoreEmergencyPauseEvent(ctx context.Context, e *EmergencyPauseEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreEmergencyPauseEvent(ctx, e)
}

func (w timedWriter) StoreDepositMintProposal(ctx context.Context, p *DepositMintProposal) error {
	p.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreDepositMintProposal(ctx, p)
}

func (w timedWriter) StoreMaxProposalsUpdateEvent(ctx context.Context, e *MaxProposalsUpdateEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreMaxProposalsUpdateEvent(ctx, e)
}

func (w timedWriter) StoreProposalExecutionSkippedEvent(ctx context.Context, e *ProposalExecutionSkippedEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreProposalExecutionSkippedEvent(ctx, e)
}

func (w timedWriter) StoreAuthorizedAccountEvent(ctx context.Context, e *AuthorizedAccountEvent) error {
	e.Timestamp = w.blockTime
	return w.SystemContractWriter.StoreAuthorizedAccountEvent(ctx, e)
}
