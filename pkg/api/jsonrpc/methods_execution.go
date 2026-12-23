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

func (h *Handler) getExecutionAccount(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return h.getExecutionState(ctx, "account", params)
}

func (h *Handler) getExecutionStorage(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return h.getExecutionState(ctx, "storage", params)
}

func (h *Handler) getExecutionCode(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return h.getExecutionState(ctx, "code", params)
}

// executionSpecs describes the methods of this file.
func executionSpecs() []Spec {
	address := patterned(required("address", ParamAddress), patternAddress)
	return []Spec{
		{Name: "getExecutionAccount", Summary: "Returns an account of the visible execution state.",
			Params: []ParamDescriptor{address}, ParamStructure: ParamsByName, Access: AccessRead,
			builtin: (*Handler).getExecutionAccount},
		{Name: "getExecutionStorage", Summary: "Returns a storage slot of the visible execution state.",
			Params: []ParamDescriptor{address, patterned(required("slot", ParamHash), patternWordAnyX)}, ParamStructure: ParamsByName, Access: AccessRead,
			builtin: (*Handler).getExecutionStorage},
		{Name: "getExecutionCode", Summary: "Returns the code of an account in the visible execution state.",
			Params: []ParamDescriptor{address}, ParamStructure: ParamsByName, Access: AccessRead,
			builtin: (*Handler).getExecutionCode},
	}
}
