package rules

import (
	"context"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

var (
	approvalTopic = crypto.Keccak256Hash([]byte("Approval(address,address,uint256)"))
	transferTopic = crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)"))
)

// readERC20 reads an Approval or Transfer log of ERC-20: three topics and one
// word. The ERC-721 events of the same signature index their last argument
// too, and are not read.
func readERC20(l model.Log, topic common.Hash) (first, second common.Address, value *big.Int, ok bool) {
	if !shaped(l, topic, 3, common.HashLength) {
		return
	}
	first, ok1 := topicAddress(l.Topics[1])
	second, ok2 := topicAddress(l.Topics[2])
	return first, second, new(big.Int).SetBytes(l.Data), ok1 && ok2
}

// ApprovalSweepSettings are the thresholds of ApprovalSweep.
type ApprovalSweepSettings struct {
	// MinOwners is the number of accounts that have to give one spender an
	// unlimited allowance in a block, at least 2.
	MinOwners int
	// MinSweptOwners is the number of those accounts whose tokens have to be
	// moved for the finding to be high, from 1 to MinOwners.
	MinSweptOwners int
	// MinAllowance is the smallest allowance that counts as unlimited, in the
	// token's base units.
	MinAllowance *big.Int
	// TrustedSpenders are not reported. Without Permit2 and the established
	// routers of the chain here, their ordinary users are reported.
	TrustedSpenders []common.Address
}

// DefaultApprovalSweepSettings are 5 owners, 2 of them swept, and allowances
// of 2^96-1 and more, which covers tokens whose largest allowance has 96, 160
// or 256 bits.
func DefaultApprovalSweepSettings() ApprovalSweepSettings {
	return ApprovalSweepSettings{
		MinOwners: 5, MinSweptOwners: 2,
		MinAllowance: new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 96), big.NewInt(1)),
	}
}

// ApprovalSweep reports a spender that several accounts give an unlimited
// allowance in one block.
//
// The rule: in the successful transactions of a block, at least MinOwners
// distinct owners log an ERC-20 Approval of MinAllowance or more to the same
// spender, of any tokens. The zero address and the spender are not owners. An
// approval counts even when the owner lowers or revokes it later in the block.
// An owner is swept when a later Transfer log of the same token moves a
// positive amount from them to another address, in a transaction that they did
// not send and that the spender sent or received. The finding is about the spender, is
// medium, and high when at least MinSweptOwners are swept. Its score is the
// number of owners over MinOwners. Its evidence is each owner's first
// approval of the spender and the sweeping transfers. When they exceed
// MaxEvidence, the transfers keep up to half of it or what the approvals
// leave, one of each swept owner before any second one. Both lists are in
// block order, so approvals and sweeps of accounts made for the purpose, early
// in the block, can push those of others out.
//
// The sender of an opaque transaction is the one the node reports, not checked
// against a signature, and one without a sender sweeps nothing. A transaction
// that creates a contract names no target, so it sweeps only when the spender
// sent it.
//
// It misses approvals collected over more than one block, a sweep in a later
// block, a sweep by a contract that the transaction does not name as its
// target, allowances below MinAllowance, approvals for all of ERC-721 and
// ERC-1155, and allowances given in Permit2, which logs its own event.
//
// It also reports contracts that many honest users approve in one block, such
// as a new exchange router: list them in TrustedSpenders. A relayer that
// sends transactions for owners who signed permits can look like a sweep. A
// token may log an approval when it only reduces an unlimited allowance.
//
// Nothing checks a log: a contract may log approvals and transfers of accounts
// that did neither, and so make a finding, up to high, about a router or
// another account that did nothing.
type ApprovalSweep struct {
	minOwners, minSwept int
	minAllowance        *big.Int
	trusted             map[common.Address]bool
}

// NewApprovalSweep makes the detector. It copies the settings.
func NewApprovalSweep(s ApprovalSweepSettings) (*ApprovalSweep, error) {
	trusted, err := addressSet(s.TrustedSpenders)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: trusted spenders: %w", ErrSettings, err)
	case s.MinOwners < 2:
		return nil, fmt.Errorf("%w: %d owners are not several", ErrSettings, s.MinOwners)
	case s.MinSweptOwners < 1 || s.MinSweptOwners > s.MinOwners:
		return nil, fmt.Errorf("%w: %d swept owners of %d", ErrSettings, s.MinSweptOwners, s.MinOwners)
	case s.MinAllowance == nil || s.MinAllowance.Sign() <= 0 || s.MinAllowance.BitLen() > 256:
		return nil, fmt.Errorf("%w: smallest unlimited allowance %v", ErrSettings, s.MinAllowance)
	}
	return &ApprovalSweep{
		minOwners: s.MinOwners, minSwept: s.MinSweptOwners,
		minAllowance: new(big.Int).Set(s.MinAllowance), trusted: trusted,
	}, nil
}

// ID returns "approval-sweep".
func (*ApprovalSweep) ID() string { return "approval-sweep" }

// Version returns the version of the rule.
func (*ApprovalSweep) Version() string { return version }

// Category returns anomaly.CategoryDeFiExploit.
func (*ApprovalSweep) Category() anomaly.Category { return anomaly.CategoryDeFiExploit }

type allowance struct{ token, owner, spender common.Address }

type spenderState struct {
	owners, swept map[common.Address]bool
	approvals     evidence
	// sweeps has the first sweeping transfer of each owner, repeats the others.
	sweeps, repeats evidence
}

// evidence lists both kinds of logs in one limit. The approvals of many owners
// come first in the block, so half of it is kept for the sweeping transfers.
func (s *spenderState) evidence() evidence {
	transfers := append(slices.Clip(s.sweeps.refs), s.repeats.refs...)
	sweeps := min(len(transfers), max(MaxEvidence/2, MaxEvidence-len(s.approvals.refs)))
	approvals := min(len(s.approvals.refs), MaxEvidence-sweeps)
	left := len(s.approvals.refs) - approvals + len(transfers) - sweeps
	return evidence{
		refs:    append(slices.Clip(s.approvals.refs[:approvals]), transfers[:sweeps]...),
		omitted: s.approvals.omitted + s.sweeps.omitted + s.repeats.omitted + uint(left),
	}
}

// AnalyzeBlock judges the block's approvals and the transfers after them.
func (d *ApprovalSweep) AnalyzeBlock(ctx context.Context, view anomaly.BlockAnalysisView) ([]anomaly.Finding, error) {
	approved := map[allowance]bool{}
	spenders := map[common.Address]*spenderState{}
	err := forEachLog(ctx, view, func(tx anomaly.Transaction, l model.Log) {
		if owner, spender, value, ok := readERC20(l, approvalTopic); ok {
			if spender == (common.Address{}) || owner == (common.Address{}) || owner == spender ||
				value.Cmp(d.minAllowance) < 0 || d.trusted[spender] {
				return
			}
			approved[allowance{l.Address, owner, spender}] = true
			s := spenders[spender]
			if s == nil {
				s = &spenderState{owners: map[common.Address]bool{}, swept: map[common.Address]bool{}}
				spenders[spender] = s
			}
			if !s.owners[owner] {
				s.owners[owner] = true
				s.approvals.add(view, l)
			}
			return
		}
		owner, to, value, ok := readERC20(l, transferTopic)
		// Only a transfer that takes tokens away sweeps. Without the sender of
		// an opaque transaction, it may be the owner.
		if !ok || value.Sign() == 0 || to == owner || owner == tx.From ||
			tx.Opaque && tx.From == (common.Address{}) {
			return
		}
		sweep := func(spender common.Address) {
			if approved[allowance{l.Address, owner, spender}] {
				s := spenders[spender]
				if s.swept[owner] {
					s.repeats.add(view, l)
					return
				}
				s.swept[owner] = true
				s.sweeps.add(view, l)
			}
		}
		sweep(tx.From)
		if tx.To != nil && *tx.To != tx.From {
			sweep(*tx.To)
		}
	})
	if err != nil {
		return nil, err
	}
	return findings(view, d, spenders, func(s *spenderState) (judgement, bool) {
		severity := anomaly.SeverityMedium
		if len(s.swept) >= d.minSwept {
			severity = anomaly.SeverityHigh
		}
		return judgement{
			severity: severity,
			score:    ratio(big.NewInt(int64(len(s.owners))), big.NewInt(int64(d.minOwners))),
			evidence: s.evidence(),
		}, len(s.owners) >= d.minOwners
	})
}
