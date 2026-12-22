package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/0xmhha/indexer-go/internal/api/executionstate"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func (h *Handler) getExecutionState(ctx context.Context, kind string, params json.RawMessage) (interface{}, *Error) {
	var p struct {
		Address string `json:"address"`
		Slot    string `json:"slot"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, NewError(InvalidParams, "invalid execution state params", nil)
	}
	value, err := executionstate.View(ctx, h.storage, kind, p.Address, p.Slot)
	if errors.Is(err, port.ErrInvalidData) {
		return nil, NewError(InvalidParams, "address must be 20-byte hex; storage slot must be 32-byte hex", nil)
	}
	if err != nil {
		return nil, NewError(InternalError, "execution state unavailable", err.Error())
	}
	return value, nil
}

// executionState adapts getExecutionState to one kind of state.
func executionState(kind string) func(*Handler, context.Context, json.RawMessage) (interface{}, *Error) {
	return func(h *Handler, ctx context.Context, params json.RawMessage) (interface{}, *Error) {
		return h.getExecutionState(ctx, kind, params)
	}
}

// executionSpecs describes the methods of this file.
func executionSpecs() []Spec {
	address := required("address", ParamAddress)
	return []Spec{
		{Name: "getExecutionAccount", Summary: "Returns an account of the visible execution state.",
			Params: []ParamDescriptor{address}, ParamStructure: ParamsByName, Access: AccessRead,
			builtin: executionState("account")},
		{Name: "getExecutionStorage", Summary: "Returns a storage slot of the visible execution state.",
			Params: []ParamDescriptor{address, required("slot", ParamHash)}, ParamStructure: ParamsByName, Access: AccessRead,
			builtin: executionState("storage")},
		{Name: "getExecutionCode", Summary: "Returns the code of an account in the visible execution state.",
			Params: []ParamDescriptor{address}, ParamStructure: ParamsByName, Access: AccessRead,
			builtin: executionState("code")},
	}
}
