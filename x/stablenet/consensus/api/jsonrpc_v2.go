package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/x/stablenet/consensus"
)

const (
	// maxSigningRange is the most blocks one call of
	// wbft_getValidatorSigningStats counts: each is read.
	maxSigningRange = 10_000
	// wbftFeature records the data these methods read.
	wbftFeature = "stablenet.wbft"
	// readAttempts is how often a read is made while blocks change under it.
	readAttempts = 3

	paramBlockNumber      = "blockNumber"
	paramBlockHash        = "blockHash"
	paramEpochNumber      = "epochNumber"
	paramValidatorAddress = "validatorAddress"
	paramFromBlock        = "fromBlock"
	paramToBlock          = "toBlock"
)

// The methods of JSON-RPC version 2 over the WBFT data.

// wbftCall is one call of a version 2 method: the store it reads.
type wbftCall struct {
	deps  jsonrpc.MethodDeps
	store *consensus.Store
}

// wbftReader opens the WBFT data of a call whose feature is complete.
func wbftReader(ctx context.Context, d jsonrpc.MethodDeps) (wbftCall, *jsonrpc.Error) {
	if rpcErr := jsonrpc.RequireFeature(ctx, d, wbftFeature); rpcErr != nil {
		return wbftCall{}, rpcErr
	}
	store, err := consensus.Open(d.Storage, d.Logger)
	if err != nil {
		return wbftCall{}, jsonrpc.InternalFailure(ctx, d.Logger, "failed to open WBFT data", err)
	}
	return wbftCall{deps: d, store: store}, nil
}

// errBlockNotFound refuses a height outside the stored blocks.
func errBlockNotFound() *jsonrpc.Error {
	return jsonrpc.NewError(jsonrpc.BlockNotFound, "block not found", nil)
}

// latest returns the height of the newest stored block.
func (c wbftCall) latest(ctx context.Context) (uint64, *jsonrpc.Error) {
	latest, err := c.deps.Storage.GetLatestHeight(ctx)
	if errors.Is(err, port.ErrNotFound) {
		return 0, errBlockNotFound()
	}
	if err != nil {
		return 0, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to get latest height", err)
	}
	return latest, nil
}

// requireStored refuses a height above latest or without a stored block.
func (c wbftCall) requireStored(ctx context.Context, height, latest uint64) *jsonrpc.Error {
	if height <= latest {
		stored, err := c.deps.Storage.HasBlock(ctx, height)
		if err != nil {
			return jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to look up a block", err, zap.Uint64(paramBlockNumber, height))
		}
		if stored {
			return nil
		}
	}
	return errBlockNotFound()
}

// hashAt returns the hash of the stored block at height, the zero hash when
// there is none.
func (c wbftCall) hashAt(ctx context.Context, height uint64) (common.Hash, *jsonrpc.Error) {
	block, err := c.deps.Storage.GetBlock(ctx, height)
	if errors.Is(err, port.ErrNotFound) {
		return common.Hash{}, nil
	}
	if err != nil {
		return common.Hash{}, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to get block", err, zap.Uint64(paramBlockNumber, height))
	}
	return block.Hash, nil
}

// sameBlock answers with read once the newest block it depends on, the one
// at highest or the latest below it, is the same before and after it, and
// reads again otherwise. The store can be written to while it is read, and a
// block's hash covers every block below it: records written up to that block
// are then of one chain. read is given the latest height of its attempt.
func (c wbftCall) sameBlock(ctx context.Context, highest uint64,
	read func(latest uint64) (interface{}, *jsonrpc.Error)) (interface{}, *jsonrpc.Error) {
	var height uint64
	for range readAttempts {
		latest, rpcErr := c.latest(ctx)
		if rpcErr != nil {
			return nil, rpcErr
		}
		height = min(highest, latest)
		before, rpcErr := c.hashAt(ctx, height)
		if rpcErr != nil {
			return nil, rpcErr
		}
		out, readErr := read(latest)
		after, rpcErr := c.hashAt(ctx, height)
		if rpcErr != nil {
			return nil, rpcErr
		}
		if before == after {
			return out, readErr
		}
	}
	return nil, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to read a block that stayed the same",
		errors.New("the block changed during every read"), zap.Uint64(paramBlockNumber, height))
}

// above is the block after height, or height when there is none.
func above(height uint64) uint64 {
	if height < math.MaxUint64 {
		return height + 1
	}
	return height
}

// numberedFromGenesis reports whether epoch numbers are those of the chain:
// an index that started after genesis numbered its first epoch from a default
// epoch length.
func (c wbftCall) numberedFromGenesis(ctx context.Context) (bool, *jsonrpc.Error) {
	first, err := c.store.GetEpochInfo(ctx, 0)
	if errors.Is(err, port.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to get epoch info", err)
	}
	return first.BlockNumber == 0, nil
}

// unnumbered says why an epoch cannot be named by number. An index that holds
// the genesis block started there, so its epoch should be numbered.
func (c wbftCall) unnumbered(ctx context.Context) *jsonrpc.Error {
	const message = "failed to get epoch info"
	fromGenesis, err := c.deps.Storage.HasBlock(ctx, 0)
	if err != nil {
		return jsonrpc.InternalFailure(ctx, c.deps.Logger, message, err)
	}
	if fromGenesis {
		return jsonrpc.InternalFailure(ctx, c.deps.Logger, message,
			errors.New("no WBFT epoch was read from the genesis block"))
	}
	return jsonrpc.IndexIncompleteError(wbftFeature)
}

// epochV2 writes an epoch. numbered says whether its number is to be told.
func epochV2(info *consensus.EpochInfo, numbered bool) (map[string]any, error) {
	candidates := make([]map[string]any, len(info.Candidates))
	for i, candidate := range info.Candidates {
		candidates[i] = map[string]any{
			"address":   jsonrpc.LowerAddress(candidate.Address),
			"diligence": jsonrpc.Quantity(candidate.Diligence),
		}
	}
	validators := make([]map[string]any, len(info.Validators))
	for i, index := range info.Validators {
		if uint64(index) >= uint64(len(info.Candidates)) {
			return nil, errors.New("a validator of the epoch names no candidate")
		}
		validators[i] = map[string]any{"address": jsonrpc.LowerAddress(info.Candidates[index].Address)}
		// The keys are in the order of the validators; without one for
		// each, none can be told apart.
		if len(info.BLSPublicKeys) == len(info.Validators) {
			validators[i]["blsPublicKey"] = hexutil.Encode(info.BLSPublicKeys[i])
		}
	}
	out := map[string]any{
		"blockNumber": jsonrpc.Quantity(info.BlockNumber),
		"validators":  validators,
		"candidates":  candidates,
	}
	if numbered {
		out[paramEpochNumber] = jsonrpc.Quantity(info.EpochNumber)
	}
	return out, nil
}

func blockExtraV2(extra *consensus.WBFTBlockExtra, numbered bool) (map[string]any, error) {
	out := map[string]any{
		"blockNumber":  jsonrpc.Quantity(extra.BlockNumber),
		"blockHash":    extra.BlockHash.Hex(),
		"timestamp":    jsonrpc.Quantity(extra.Timestamp),
		"round":        jsonrpc.Quantity(uint64(extra.Round)),
		"prevRound":    jsonrpc.Quantity(uint64(extra.PrevRound)),
		"randaoReveal": hexutil.Encode(extra.RandaoReveal),
	}
	if extra.GasTip != nil {
		out["gasTip"] = jsonrpc.SignedQuantity(extra.GasTip)
	}
	for name, seal := range map[string]*consensus.WBFTAggregatedSeal{
		"preparedSeal":      extra.PreparedSeal,
		"committedSeal":     extra.CommittedSeal,
		"prevPreparedSeal":  extra.PrevPreparedSeal,
		"prevCommittedSeal": extra.PrevCommittedSeal,
	} {
		if seal != nil {
			out[name] = map[string]any{"sealers": hexutil.Encode(seal.Sealers), "signature": hexutil.Encode(seal.Signature)}
		}
	}
	if extra.EpochInfo != nil {
		epoch, err := epochV2(extra.EpochInfo, numbered)
		if err != nil {
			return nil, err
		}
		out["epoch"] = epoch
	}
	return out, nil
}

// null answers "there is none": a nil result would leave "result" out.
func null() json.RawMessage { return json.RawMessage("null") }

func getBlockExtraV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	var req struct{ BlockNumber, BlockHash json.RawMessage }
	if rpcErr := jsonrpc.DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	selected, rpcErr := jsonrpc.ReadSelector([]string{paramBlockNumber, paramBlockHash}, req.BlockNumber, req.BlockHash)
	if rpcErr != nil {
		return nil, rpcErr
	}
	byHash := selected == 1
	var number uint64
	var hash common.Hash
	if byHash {
		hash, rpcErr = jsonrpc.ReadHash(req.BlockHash, paramBlockHash)
	} else {
		number, rpcErr = jsonrpc.ReadQuantity(req.BlockNumber, paramBlockNumber)
	}
	if rpcErr != nil {
		return nil, rpcErr
	}
	c, rpcErr := wbftReader(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if byHash {
		block, err := d.Storage.GetBlockByHash(ctx, hash)
		if errors.Is(err, port.ErrNotFound) {
			return null(), nil
		}
		if err != nil {
			return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to get block", err)
		}
		number = block.Number
	}
	return c.sameBlock(ctx, number, func(latest uint64) (interface{}, *jsonrpc.Error) {
		if byHash {
			// The block of the hash may have been replaced.
			current, rpcErr := c.hashAt(ctx, number)
			if rpcErr != nil || current != hash {
				return null(), rpcErr
			}
		} else if rpcErr := c.requireStored(ctx, number, latest); rpcErr != nil {
			return nil, rpcErr
		}
		return c.blockExtra(ctx, number)
	})
}

// blockExtra answers the WBFT data of a stored block.
func (c wbftCall) blockExtra(ctx context.Context, number uint64) (interface{}, *jsonrpc.Error) {
	extra, err := c.store.GetWBFTBlockExtra(ctx, number)
	if errors.Is(err, port.ErrNotFound) {
		return null(), nil
	}
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to get WBFT block extra", err)
	}
	numbered := false
	if extra.EpochInfo != nil {
		var rpcErr *jsonrpc.Error
		if numbered, rpcErr = c.numberedFromGenesis(ctx); rpcErr != nil {
			return nil, rpcErr
		}
	}
	out, err := blockExtraV2(extra, numbered)
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to read WBFT block extra", err)
	}
	return out, nil
}

func getEpochV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	var req struct{ EpochNumber json.RawMessage }
	if rpcErr := jsonrpc.DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	byNumber := jsonrpc.Given(req.EpochNumber) != nil
	var number uint64
	if byNumber {
		var rpcErr *jsonrpc.Error
		if number, rpcErr = jsonrpc.ReadQuantity(req.EpochNumber, paramEpochNumber); rpcErr != nil {
			return nil, rpcErr
		}
	}
	c, rpcErr := wbftReader(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	numbered, rpcErr := c.numberedFromGenesis(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	var info *consensus.EpochInfo
	var err error
	switch {
	case !byNumber:
		info, err = c.store.GetLatestEpochInfo(ctx)
	case numbered:
		info, err = c.store.GetEpochInfo(ctx, number)
	default:
		return nil, c.unnumbered(ctx)
	}
	if errors.Is(err, port.ErrNotFound) {
		return null(), nil
	}
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to get epoch info", err)
	}
	out, err := epochV2(info, numbered)
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, d.Logger, "failed to read epoch info", err)
	}
	return out, nil
}

func getBlockSignersV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	var req struct{ BlockNumber json.RawMessage }
	if rpcErr := jsonrpc.DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	number, rpcErr := jsonrpc.ReadQuantity(req.BlockNumber, paramBlockNumber)
	if rpcErr != nil {
		return nil, rpcErr
	}
	c, rpcErr := wbftReader(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// The signers of a block are written with the next one.
	return c.sameBlock(ctx, above(number), func(latest uint64) (interface{}, *jsonrpc.Error) {
		return c.blockSigners(ctx, number, latest)
	})
}

func (c wbftCall) blockSigners(ctx context.Context, number, latest uint64) (interface{}, *jsonrpc.Error) {
	if number > latest {
		return nil, errBlockNotFound()
	}
	block, err := c.deps.Storage.GetBlock(ctx, number)
	if errors.Is(err, port.ErrNotFound) {
		return nil, errBlockNotFound()
	}
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to get block", err, zap.Uint64(paramBlockNumber, number))
	}
	// Nothing records the signers of the newest block yet.
	if number == latest {
		return null(), nil
	}
	preparers, committers, err := c.store.GetBlockSigners(ctx, number)
	if err != nil {
		return nil, jsonrpc.InternalFailure(ctx, c.deps.Logger, "failed to get block signers", err, zap.Uint64(paramBlockNumber, number))
	}
	// Nothing recorded: not that nobody signed.
	if len(preparers) == 0 && len(committers) == 0 {
		return null(), nil
	}
	return map[string]any{
		"blockNumber": jsonrpc.Quantity(number),
		"blockHash":   block.Hash.Hex(),
		"preparers":   sortedAddresses(preparers),
		"committers":  sortedAddresses(committers),
	}, nil
}

// sortedAddresses writes addresses in the order of their bytes.
func sortedAddresses(addresses []common.Address) []string {
	slices.SortFunc(addresses, common.Address.Cmp)
	out := make([]string, len(addresses))
	for i, address := range addresses {
		out[i] = jsonrpc.LowerAddress(address)
	}
	return out
}

func getValidatorSigningStatsV2(ctx context.Context, d jsonrpc.MethodDeps, params json.RawMessage) (interface{}, *jsonrpc.Error) {
	var req struct{ ValidatorAddress, FromBlock, ToBlock json.RawMessage }
	if rpcErr := jsonrpc.DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	validator, rpcErr := jsonrpc.ReadAddress(req.ValidatorAddress, paramValidatorAddress)
	if rpcErr != nil {
		return nil, rpcErr
	}
	from, rpcErr := jsonrpc.ReadQuantity(req.FromBlock, paramFromBlock)
	if rpcErr != nil {
		return nil, rpcErr
	}
	to, rpcErr := jsonrpc.ReadQuantity(req.ToBlock, paramToBlock)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if from > to {
		return nil, jsonrpc.NewError(jsonrpc.InvalidParams, "fromBlock is above toBlock", nil)
	}
	if to-from >= maxSigningRange {
		return nil, jsonrpc.NewError(jsonrpc.InvalidParams, "the range holds more than 10000 blocks", nil)
	}
	c, rpcErr := wbftReader(ctx, d)
	if rpcErr != nil {
		return nil, rpcErr
	}
	// The signers of toBlock are written with the block above it.
	return c.sameBlock(ctx, above(to), func(latest uint64) (interface{}, *jsonrpc.Error) {
		return c.signingStats(ctx, validator, from, to, latest)
	})
}

// signingStats counts what validator signed and proposed in [from, to].
func (c wbftCall) signingStats(ctx context.Context, validator common.Address,
	from, to, latest uint64) (interface{}, *jsonrpc.Error) {
	const message = "failed to get validator signing stats"
	for _, height := range []uint64{to, from} {
		if rpcErr := c.requireStored(ctx, height, latest); rpcErr != nil {
			return nil, rpcErr
		}
	}
	// The newest block has no signers yet. The counts are bounded by the
	// height read here, so a block committed meanwhile is not counted.
	stats := &consensus.ValidatorSigningStats{}
	signingTo, counted := uint64(0), latest > from
	if counted {
		signingTo = min(to, latest-1)
		var err error
		if stats, err = c.store.GetValidatorSigningStats(ctx, validator, from, signingTo); err != nil {
			return nil, jsonrpc.InternalFailure(ctx, c.deps.Logger, message, err)
		}
	}
	proposed, lastProposed := stats.BlocksProposed, stats.LastProposedBlock
	if to == latest { // above what was counted
		block, err := c.deps.Storage.GetBlock(ctx, to)
		if err != nil {
			return nil, jsonrpc.InternalFailure(ctx, c.deps.Logger, message, err)
		}
		if block.Miner == validator {
			proposed, lastProposed = proposed+1, to
		}
	}
	out := map[string]any{
		"validatorAddress":   jsonrpc.LowerAddress(validator),
		"fromBlock":          jsonrpc.Quantity(from),
		"toBlock":            jsonrpc.Quantity(to),
		"signingToBlock":     nil,
		"prepareSignedCount": stats.PrepareSignCount,
		"prepareMissedCount": stats.PrepareMissCount,
		"commitSignedCount":  stats.CommitSignCount,
		"commitMissedCount":  stats.CommitMissCount,
		"blocksProposed":     proposed,
	}
	// Nobody signs block 0.
	if counted && signingTo > 0 {
		out["signingToBlock"] = jsonrpc.Quantity(signingTo)
	}
	if proposed > 0 {
		out["lastProposedBlock"] = jsonrpc.Quantity(lastProposed)
	}
	if stats.CommitSignCount > 0 {
		out["lastCommittedBlock"] = jsonrpc.Quantity(stats.LastCommittedBlock)
	}
	return out, nil
}
