package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/0xmhha/indexer-go/internal/api/executioncalls"
)

func (h *Handler) getExecutionCalls(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	p, err := executioncalls.DecodeParams(params)
	if err != nil {
		return nil, NewError(InvalidParams, "invalid_execution_call_query", nil)
	}
	result, err := executioncalls.View(ctx, h.storage, p)
	if err != nil {
		var e *executioncalls.ContractError
		if !errors.As(err, &e) {
			e = executioncalls.Error(err)
		}
		return nil, h.executionCallFailure(ctx, e)
	}
	return result, nil
}

// executionCallFailure is the answer of a refused or failed call query.
func (h *Handler) executionCallFailure(ctx context.Context, e *executioncalls.ContractError) *Error {
	code := SnapshotUnavailable
	switch e.Code {
	case "invalid_execution_call_query":
		code = InvalidParams
	case callsNotCollected:
		code = ExecutionCallsNotCollected
	case callCursorStale:
		code = ExecutionCallCursorStale
	}
	if cause := e.Cause(); cause != nil {
		logFailure(ctx, h.logger, e.Code, cause)
	}
	return NewError(code, e.Code, e.Extensions())
}

// executionCallSpecs describes the methods of this file. The params are
// strict: unknown names, repeated names and nulls are refused.
func executionCallSpecs() []Spec {
	return []Spec{
		{Name: "getExecutionCalls", Summary: "Returns the collected calls of an address in a block range.",
			Params: []ParamDescriptor{
				patterned(required("address", ParamAddress), patternAddress),
				patterned(required("fromBlock", ParamDecimal), patternDigits),
				described(patterned(required("toBlock", ParamDecimal), patternDigits),
					"a string of decimal digits, not before fromBlock; a range spans at most 128 blocks"),
				described(ParamDescriptor{Name: "limit", Type: ParamInteger, Minimum: bound(1), Maximum: bound(256)}, "50 when absent"),
				described(optional("selection", ParamString), "canonical (when absent) or orphan"),
				described(patterned(optional("orphanEpoch", ParamDecimal), patternDigits),
					"required, and above 0, when selection is orphan; refused otherwise"),
				optional("partial", ParamBoolean),
				optional("cursor", ParamString),
			},
			ParamStructure: ParamsByName, Access: AccessRead, builtin: (*Handler).getExecutionCalls},
	}
}
