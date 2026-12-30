package jsonrpc

// Version 2 of eth_getLogs, and how it reads a log filter object. The limits
// and the reads of the store are those of version 1.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// The members of a version 2 log filter object.
const (
	memberFromBlock = "fromBlock"
	memberToBlock   = "toBlock"
	memberAddress   = "address"
	memberTopics    = "topics"
	memberBlockHash = "blockHash"
)

// logObject is a version 2 log filter object as it was read.
type logObject struct {
	// filter holds the addresses and topics; the block range is not set.
	filter    port.LogFilter
	from, to  blockRef
	blockHash *common.Hash
}

// readLogObject reads the filter object that params hold: the members that
// fields describes, each once. A null member counts as absent, and an absent
// fromBlock or toBlock is the latest block, as the Ethereum specification
// has it.
func readLogObject(params json.RawMessage, fields []ParamDescriptor) (*logObject, *Error) {
	args, rpcErr := positional(params, 1, "filter")
	if rpcErr != nil {
		return nil, rpcErr
	}
	if args[0][0] != '{' {
		return nil, invalidParams("filter must be an object")
	}
	if rpcErr := checkMemberNames(args[0], fields, ""); rpcErr != nil {
		return nil, rpcErr
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(args[0], &members); err != nil {
		return nil, invalidParams("filter is not readable")
	}
	for name, raw := range members {
		if string(raw) == "null" {
			delete(members, name)
		}
	}

	q := &logObject{from: blockRef{latest: true}, to: blockRef{latest: true}}
	if raw, ok := members[memberAddress]; ok {
		if q.filter.Addresses, rpcErr = readAddresses(raw); rpcErr != nil {
			return nil, rpcErr
		}
	}
	if raw, ok := members[memberTopics]; ok {
		if q.filter.Topics, rpcErr = readTopics(raw); rpcErr != nil {
			return nil, rpcErr
		}
	}
	if rpcErr := validateLogFilterSize(&q.filter); rpcErr != nil {
		return nil, rpcErr
	}

	from, hasFrom := members[memberFromBlock]
	to, hasTo := members[memberToBlock]
	if raw, ok := members[memberBlockHash]; ok {
		if hasFrom || hasTo {
			return nil, invalidParams("cannot specify both blockHash and block range")
		}
		hash, rpcErr := readHash(raw, memberBlockHash)
		if rpcErr != nil {
			return nil, rpcErr
		}
		q.blockHash = &hash
	}
	if hasFrom {
		if q.from, rpcErr = readBlockRef(from, memberFromBlock); rpcErr != nil {
			return nil, rpcErr
		}
	}
	if hasTo {
		if q.to, rpcErr = readBlockRef(to, memberToBlock); rpcErr != nil {
			return nil, rpcErr
		}
	}
	return q, nil
}

// readAddresses reads one address or an array of them.
func readAddresses(raw json.RawMessage) ([]common.Address, *Error) {
	const kind = memberAddress + " must be an address or an array of addresses"
	switch raw[0] {
	case '"':
		a, rpcErr := readAddress(raw, memberAddress)
		if rpcErr != nil {
			return nil, rpcErr
		}
		return []common.Address{a}, nil
	case '[':
		var elements []json.RawMessage
		if err := json.Unmarshal(raw, &elements); err != nil {
			return nil, invalidParams(kind)
		}
		out := make([]common.Address, len(elements))
		for i, element := range elements {
			a, rpcErr := readAddress(element, fmt.Sprintf("%s[%d]", memberAddress, i))
			if rpcErr != nil {
				return nil, rpcErr
			}
			out[i] = a
		}
		return out, nil
	}
	return nil, invalidParams(kind)
}

// readTopics reads the topic positions: null for any, a hash, or an array of
// hashes of which one must match.
func readTopics(raw json.RawMessage) ([][]common.Hash, *Error) {
	var positions []json.RawMessage
	if raw[0] != '[' || json.Unmarshal(raw, &positions) != nil {
		return nil, invalidParams(memberTopics + " must be an array")
	}
	out := make([][]common.Hash, len(positions))
	for i, position := range positions {
		name := fmt.Sprintf("%s[%d]", memberTopics, i)
		position = bytes.Trim(position, jsonSpace)
		switch {
		case string(position) == "null":
		case position[0] == '"':
			hash, rpcErr := readHash(position, name)
			if rpcErr != nil {
				return nil, rpcErr
			}
			out[i] = []common.Hash{hash}
		case position[0] == '[':
			var values []json.RawMessage
			if err := json.Unmarshal(position, &values); err != nil {
				return nil, invalidParams(name + " is not readable")
			}
			out[i] = make([]common.Hash, len(values))
			for j, value := range values {
				hash, rpcErr := readHash(value, fmt.Sprintf("%s[%d]", name, j))
				if rpcErr != nil {
					return nil, rpcErr
				}
				out[i][j] = hash
			}
		default:
			return nil, invalidParams(name + " must be a hash, an array of hashes or null")
		}
	}
	return out, nil
}

// blockNumber returns the number of the block ref names; the latest of an
// empty store is 0.
func (h *Handler) blockNumber(ctx context.Context, ref blockRef) (uint64, *Error) {
	if !ref.latest {
		return ref.number, nil
	}
	latest, err := h.storage.GetLatestHeight(ctx)
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return 0, InternalFailure(ctx, h.logger, "failed to get latest height", err)
	}
	return latest, nil
}

// blockRange resolves the range of q into its filter.
func (h *Handler) blockRange(ctx context.Context, q *logObject) *Error {
	var rpcErr *Error
	if q.filter.FromBlock, rpcErr = h.blockNumber(ctx, q.from); rpcErr != nil {
		return rpcErr
	}
	q.filter.ToBlock = q.filter.FromBlock
	if q.from != q.to {
		q.filter.ToBlock, rpcErr = h.blockNumber(ctx, q.to)
	}
	return rpcErr
}

// inverted reports whether the caller wrote both ends of the range and it
// ends before it starts. A range with the latest block at one end is only
// empty then, as in go-ethereum.
func (q *logObject) inverted() bool {
	return !q.from.latest && !q.to.latest && q.from.number > q.to.number
}

// endsAtGenesis reports whether q names block 0 as its end. The stores read a
// ToBlock of 0 as "up to latest", so such a range is not given to them.
func (q *logObject) endsAtGenesis() bool { return !q.to.latest && q.to.number == 0 }

// logsInRange is getLogsBounded with no logs for a range that starts after its
// end: the head may be below the first block of a filter that follows it.
func (h *Handler) logsInRange(ctx context.Context, filter *port.LogFilter) ([]*model.Log, *Error) {
	resolved := *filter
	if resolved.ToBlock == 0 {
		var rpcErr *Error
		if resolved.ToBlock, rpcErr = h.blockNumber(ctx, blockRef{latest: true}); rpcErr != nil {
			return nil, rpcErr
		}
	}
	if resolved.FromBlock > resolved.ToBlock {
		return nil, nil
	}
	return h.getLogsBounded(ctx, &resolved)
}

// ethGetLogsV2 returns the logs that match a filter, in the version 2 form.
func (h *Handler) ethGetLogsV2(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	q, rpcErr := readLogObject(params, getLogsFieldsV2())
	if rpcErr != nil {
		return nil, rpcErr
	}
	if q.blockHash != nil {
		block, err := h.storage.GetBlockByHash(ctx, *q.blockHash)
		if errors.Is(err, port.ErrNotFound) {
			return nullResult(), nil
		}
		if err != nil {
			return nil, InternalFailure(ctx, h.logger, "failed to get block", err, zap.Stringer("hash", q.blockHash))
		}
		if block.Number == 0 {
			// The genesis block has no logs.
			return []json.RawMessage{}, nil
		}
		q.filter.FromBlock, q.filter.ToBlock = block.Number, block.Number
	} else {
		if q.inverted() {
			return nil, errInvalidBlockRange()
		}
		if q.endsAtGenesis() {
			return []json.RawMessage{}, nil
		}
		if rpcErr := h.blockRange(ctx, q); rpcErr != nil {
			return nil, rpcErr
		}
	}
	logs, rpcErr := h.logsInRange(ctx, &q.filter)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if q.blockHash != nil {
		// The stores filter by number; keep only the requested block's logs.
		logs = logsOfBlock(logs, *q.blockHash)
	}
	return h.encodeLogs(ctx, logs, false)
}

// logFilterFieldsV2 are the members of a version 2 log filter object, without
// blockHash. A null member counts as left out.
func logFilterFieldsV2() []ParamDescriptor {
	block := func(name string) ParamDescriptor {
		return ParamDescriptor{Name: name, Type: ParamString, Pattern: patternBlockTag, Nullable: true,
			Description: "a hex quantity, earliest (block 0) or latest, which is the default"}
	}
	address := patterned(optional("", ParamAddress), patternAddress)
	hash := patterned(optional("", ParamHash), patternHash32)
	position := ParamDescriptor{Type: ParamStringOrArray, Nullable: true, MaxItems: maxLogFilterTopicValues, Items: &hash}
	addresses := ParamDescriptor{Name: memberAddress, Type: ParamStringOrArray, Nullable: true, MaxItems: maxLogFilterAddresses}
	topics := ParamDescriptor{Name: memberTopics, Type: ParamArray, Nullable: true, MaxItems: maxLogFilterTopics}
	return []ParamDescriptor{
		block(memberFromBlock),
		block(memberToBlock),
		described(each(addresses, address), "an address or a list of addresses"),
		described(each(topics, position), "by topic position: null for any, a hash, or a list of hashes"),
	}
}

// getLogsFieldsV2 are the members eth_getLogs takes on version 2.
func getLogsFieldsV2() []ParamDescriptor {
	return append(logFilterFieldsV2(), ParamDescriptor{Name: memberBlockHash, Type: ParamHash, Nullable: true,
		Pattern: patternHash32, Description: "not together with fromBlock or toBlock"})
}

// logSpecsV2 describes the methods of this file.
func logSpecsV2() []Spec {
	logs := nullableResult(arrayResult(refResult(shapeLog)))
	return []Spec{
		{Name: "eth_getLogs", Summary: "Returns the logs that match a filter; null for a block hash that is not indexed.",
			Params:         []ParamDescriptor{{Name: "filter", Type: ParamObject, Required: true, Fields: getLogsFieldsV2()}},
			ParamStructure: ParamsByPosition, Access: AccessRead, Protocols: []Protocol{ProtocolV2},
			builtin: (*Handler).ethGetLogsV2, Result: &logs},
	}
}
