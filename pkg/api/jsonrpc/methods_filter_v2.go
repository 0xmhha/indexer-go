package jsonrpc

// Version 2 of the filter methods. Filters are those of version 1: an id made
// on one path works on the other, and the path of a poll decides the form of
// its answer. The methods that take no params are version 1's own.

import (
	"context"
	"encoding/json"
)

// readFilterID returns the filter id that params hold.
func readFilterID(params json.RawMessage) (string, *Error) {
	args, rpcErr := positional(params, 1, "filterId")
	if rpcErr != nil {
		return "", rpcErr
	}
	return readString(args[0], "filterId")
}

// newFilterFieldsV2 are the members eth_newFilter takes on version 2.
func newFilterFieldsV2() []ParamDescriptor {
	fields := logFilterFieldsV2()
	for i := range fields {
		if fields[i].Name == memberToBlock {
			fields[i].Description = "a hex quantity above 0, or latest, which is the default: eth_getFilterLogs then reads up to the latest block of its call"
		}
	}
	return fields
}

// ethNewFilterV2 creates a log filter from a strictly read filter object.
func (h *Handler) ethNewFilterV2(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	q, rpcErr := readLogObject(params, newFilterFieldsV2())
	if rpcErr != nil {
		return nil, rpcErr
	}
	if q.inverted() {
		return nil, errInvalidBlockRange()
	}
	if q.endsAtGenesis() {
		// A stored ToBlock of 0 means "up to latest".
		return nil, invalidParams("toBlock 0 leaves a filter no block with logs")
	}
	// The first block is fixed now. A latest last block stays open (a ToBlock
	// of 0), so that eth_getFilterLogs follows the head.
	if q.filter.FromBlock, rpcErr = h.blockNumber(ctx, q.from); rpcErr != nil {
		return nil, rpcErr
	}
	q.filter.ToBlock = q.to.number
	return h.installLogFilter(ctx, &q.filter, false)
}

func (h *Handler) ethUninstallFilterV2(_ context.Context, params json.RawMessage) (interface{}, *Error) {
	id, rpcErr := readFilterID(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.filterManager.RemoveFilter(id), nil
}

func (h *Handler) ethGetFilterChangesV2(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	id, rpcErr := readFilterID(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.filterChanges(ctx, id, clip(id))
}

func (h *Handler) ethGetFilterLogsV2(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	id, rpcErr := readFilterID(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return h.filterLogs(ctx, id, clip(id))
}

// filterSpecsV2 describes the methods of this file, and the version 2
// description of eth_newPendingTransactionFilter.
func filterSpecsV2() []Spec {
	v2 := []Protocol{ProtocolV2}
	// An empty id is not malformed: it names no filter.
	filterID := []ParamDescriptor{{Name: "filterId", Type: ParamString, Required: true, MayBeEmpty: true}}
	// A filter id is the server's to choose.
	id := stringResult("")
	logs := arrayResult(refResult(shapeLog))
	changes := arrayResult(anyOfResult(refResult(shapeLog), hashResult))
	changes.Description = "logs for a log filter, block hashes for a block filter"
	return []Spec{
		{Name: "eth_newFilter", Summary: "Creates a log filter.",
			Params:         []ParamDescriptor{{Name: "filter", Type: ParamObject, Required: true, Fields: newFilterFieldsV2()}},
			ParamStructure: ParamsByPosition, Access: AccessRead, Protocols: v2, keepsLateAnswer: true, builtin: (*Handler).ethNewFilterV2, Result: &id},
		{Name: "eth_newPendingTransactionFilter",
			Summary:        "Creates a filter of pending transactions. The indexer has no source of them, so every poll of it is an empty list.",
			ParamStructure: ParamsNone, Access: AccessRead, Protocols: v2, keepsLateAnswer: true, builtin: (*Handler).ethNewPendingTransactionFilter, Result: &id},
		{Name: "eth_uninstallFilter", Summary: "Removes a filter; false when there is none with the id.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, Protocols: v2, keepsLateAnswer: true, builtin: (*Handler).ethUninstallFilterV2, Result: &booleanResult},
		{Name: "eth_getFilterChanges", Summary: "Returns what a filter matched since the last poll: logs, or block hashes.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, Protocols: v2, keepsLateAnswer: true, builtin: (*Handler).ethGetFilterChangesV2, Result: &changes},
		{Name: "eth_getFilterLogs", Summary: "Returns every log a log filter matches.",
			Params: filterID, ParamStructure: ParamsByPosition, Access: AccessRead, Protocols: v2, builtin: (*Handler).ethGetFilterLogsV2, Result: &logs},
	}
}
