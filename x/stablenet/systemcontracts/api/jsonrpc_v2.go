package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

// The methods of JSON-RPC version 2 over the system contract data. A record
// that cannot be read is an error: nothing is left out of an answer.

const (
	// systemContractsFeature records the data these methods read.
	systemContractsFeature = "stablenet.system_contracts"

	paramAfter      = "after"
	paramLimit      = "limit"
	paramMinter     = "minter"
	paramContract   = "contract"
	paramProposalID = "proposalId"
)

// systemKV opens the records of a call whose feature is complete.
func systemKV(ctx context.Context, d jsonrpc.MethodDeps) (port.KV, *jsonrpc.Error) {
	if rpcErr := jsonrpc.RequireFeature(ctx, d, systemContractsFeature); rpcErr != nil {
		return nil, rpcErr
	}
	kv, ok := d.Storage.(port.KV)
	if !ok {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to open system contract data",
			errors.New("the storage holds no key values"))
	}
	return kv, nil
}

// null answers "there is none": a nil result would leave "result" out.
func null() json.RawMessage { return json.RawMessage("null") }

// scanPrefix calls fn with the records under prefix from the key lower on,
// until fn returns false or an error.
func scanPrefix(ctx context.Context, kv port.KV, prefix, lower []byte, fn func(suffix string, value []byte) (bool, error)) error {
	var failed error
	err := kv.Scan(ctx, lower, append(slices.Clone(prefix), 0xff), false, func(key, value []byte) bool {
		var more bool
		more, failed = fn(strings.TrimPrefix(string(key), string(prefix)), value)
		return more && failed == nil
	})
	return errors.Join(err, failed)
}

// pageByAddress returns a page of an index keyed by address, in the order of
// its keys, and the cursor of the next page: the last address of this one.
func pageByAddress[T any](ctx context.Context, kv port.KV, prefix []byte, key func(common.Address) []byte, page port.Page,
	item func(common.Address, []byte) T) (items []T, next string, rpcErr *jsonrpc.Error, err error) {
	lower := prefix
	if page.After != "" {
		after := common.HexToAddress(page.After)
		if page.After != jsonrpc.LowerAddress(after) {
			return nil, "", jsonrpc.InvalidCursorError(), nil
		}
		lower = append(key(after), 0) // just past its record
	}
	var last common.Address
	err = scanPrefix(ctx, kv, prefix, lower, func(suffix string, value []byte) (bool, error) {
		if !common.IsHexAddress(suffix) {
			return false, fmt.Errorf("index key %q names no address", suffix)
		}
		if len(items) == page.Limit {
			next = jsonrpc.LowerAddress(last)
			return false, nil
		}
		last = common.HexToAddress(suffix)
		items = append(items, item(last, value))
		return true, nil
	})
	return items, next, nil, err
}

// readPage reads the params of a list.
func readPage(params json.RawMessage) (port.Page, *jsonrpc.Error) {
	var req struct{ After, Limit json.RawMessage }
	if rpcErr := jsonrpc.DecodeParams(params, &req); rpcErr != nil {
		return port.Page{}, rpcErr
	}
	return jsonrpc.ReadPage(req.After, req.Limit)
}

// listOf is the answer of a list: its items under name, and the cursor of
// the next page, null on the last.
func listOf[T any](name string, items []T, next string) map[string]any {
	if items == nil {
		items = []T{}
	}
	out := map[string]any{name: items, "nextCursor": nil}
	if next != "" {
		out["nextCursor"] = next
	}
	return out
}

// minterV2 writes a minter with its record in the index of active minters.
func minterV2(minter common.Address, allowance []byte) map[string]any {
	return map[string]any{
		"minter":              jsonrpc.LowerAddress(minter),
		"configuredAllowance": jsonrpc.SignedQuantity(new(big.Int).SetBytes(allowance)),
	}
}

func listActiveMintersV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	page, rpcErr := readPage(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	kv, rpcErr := systemKV(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	minters, next, rpcErr, err := pageByAddress(ctx, kv, sc.MinterActiveIndexKeyPrefix(), sc.MinterActiveIndexKey, page, minterV2)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to list active minters", err)
	}
	return listOf("minters", minters, next), nil
}

func listBlacklistedAddressesV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	page, rpcErr := readPage(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	kv, rpcErr := systemKV(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	addresses, next, rpcErr, err := pageByAddress(ctx, kv, sc.BlacklistActiveIndexKeyPrefix(), sc.BlacklistActiveIndexKey, page,
		func(address common.Address, _ []byte) string { return jsonrpc.LowerAddress(address) })
	if rpcErr != nil {
		return nil, rpcErr
	}
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to list blacklisted addresses", err)
	}
	return listOf("addresses", addresses, next), nil
}

func getMinterAllowanceV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	var req struct{ Minter json.RawMessage }
	if rpcErr := jsonrpc.DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	minter, rpcErr := jsonrpc.ReadAddress(req.Minter, paramMinter)
	if rpcErr != nil {
		return nil, rpcErr
	}
	kv, rpcErr := systemKV(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// The store answers 0 for a minter without a record; the record tells
	// them apart.
	allowance, err := kv.Get(ctx, sc.MinterActiveIndexKey(minter))
	if errors.Is(err, port.ErrNotFound) {
		return null(), nil
	}
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to get minter allowance", err)
	}
	return minterV2(minter, allowance), nil
}

// readProposalKey reads the params that name a proposal.
func readProposalKey(params json.RawMessage) (common.Address, *big.Int, *jsonrpc.Error) {
	var req struct{ Contract, ProposalID json.RawMessage }
	if rpcErr := jsonrpc.DecodeParams(params, &req); rpcErr != nil {
		return common.Address{}, nil, rpcErr
	}
	contract, rpcErr := jsonrpc.ReadAddress(req.Contract, paramContract)
	if rpcErr != nil {
		return common.Address{}, nil, rpcErr
	}
	var text string
	if err := json.Unmarshal(req.ProposalID, &text); err == nil {
		if id, err := hexutil.DecodeBig(text); err == nil {
			return contract, id, nil
		}
	}
	return common.Address{}, nil, jsonrpc.NewError(jsonrpc.InvalidParams, "proposalId must be a hex quantity", nil)
}

func proposalV2(p *sc.Proposal) (map[string]any, error) {
	switch p.Status {
	case sc.ProposalStatusNone, sc.ProposalStatusVoting, sc.ProposalStatusApproved, sc.ProposalStatusExecuted,
		sc.ProposalStatusCancelled, sc.ProposalStatusExpired, sc.ProposalStatusFailed, sc.ProposalStatusRejected:
	default:
		return nil, fmt.Errorf("unknown proposal status %d", p.Status)
	}
	if p.ProposalID == nil || p.MemberVersion == nil {
		return nil, errors.New("the proposal record lacks a number")
	}
	out := map[string]any{
		paramContract:       jsonrpc.LowerAddress(p.Contract),
		paramProposalID:     jsonrpc.SignedQuantity(p.ProposalID),
		"proposer":          jsonrpc.LowerAddress(p.Proposer),
		"actionType":        common.Hash(p.ActionType).Hex(),
		"callData":          hexutil.Encode(p.CallData),
		"memberVersion":     jsonrpc.SignedQuantity(p.MemberVersion),
		"requiredApprovals": jsonrpc.Quantity(uint64(p.RequiredApprovals)),
		"status":            p.Status.String(),
		"blockNumber":       jsonrpc.Quantity(p.BlockNumber),
		"transactionHash":   p.TxHash.Hex(),
	}
	if p.CreatedAt != 0 {
		out["timestamp"] = jsonrpc.Quantity(p.CreatedAt)
	}
	// A database indexed before a failed execution stopped marking proposals
	// executed can hold the block with another status.
	if p.ExecutedAt != nil && p.Status == sc.ProposalStatusExecuted {
		out["executedBlockNumber"] = jsonrpc.Quantity(*p.ExecutedAt)
	}
	return out, nil
}

func getProposalV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	contract, id, rpcErr := readProposalKey(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if _, rpcErr := systemKV(ctx, d); rpcErr != nil {
		return nil, rpcErr
	}
	reader := readerOf(d.Storage, d.Logger)
	if reader == nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to open system contract data",
			errors.New("the storage holds no system contract data"))
	}
	proposal, err := reader.GetProposalById(ctx, contract, id)
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to get proposal", err)
	}
	if proposal == nil {
		return null(), nil
	}
	out, err := proposalV2(proposal)
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to read proposal", err)
	}
	return out, nil
}

func listProposalVotesV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	contract, id, rpcErr := readProposalKey(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	kv, rpcErr := systemKV(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// One record per voting member, so the list is bounded by the members a
	// contract can have. The store's own read skips a vote it cannot decode.
	var votes []*sc.ProposalVote
	prefix := sc.ProposalVoteKeyPrefix(contract, id.String())
	err := scanPrefix(ctx, kv, prefix, prefix, func(_ string, value []byte) (bool, error) {
		vote, err := sc.DecodeProposalVote(value)
		if err != nil {
			return false, fmt.Errorf("decode proposal vote: %w", err)
		}
		votes = append(votes, vote)
		return true, nil
	})
	if blocks, ok := d.Storage.(blockSource); ok {
		votes, err = withTimes(ctx, blocks, votes, err, func(v *sc.ProposalVote) (uint64, *uint64) {
			return v.BlockNumber, &v.Timestamp
		})
	}
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to list proposal votes", err)
	}
	// Without its proposal, one made before indexing began, the earlier votes
	// are missing.
	if len(votes) > 0 {
		_, err := kv.Get(ctx, sc.ProposalKey(contract, id.String()))
		if errors.Is(err, port.ErrNotFound) {
			return nil, jsonrpc.IndexIncompleteError(systemContractsFeature)
		}
		if err != nil {
			return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to get proposal", err)
		}
	}
	slices.SortStableFunc(votes, func(a, b *sc.ProposalVote) int { return a.Voter.Cmp(b.Voter) })
	out := make([]map[string]any, len(votes))
	for i, v := range votes {
		out[i] = map[string]any{
			"voter":           jsonrpc.LowerAddress(v.Voter),
			"approval":        v.Approval,
			"blockNumber":     jsonrpc.Quantity(v.BlockNumber),
			"transactionHash": v.TxHash.Hex(),
		}
		if v.Timestamp != 0 {
			out[i]["timestamp"] = jsonrpc.Quantity(v.Timestamp)
		}
	}
	return map[string]any{"votes": out}, nil
}
