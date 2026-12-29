package executioncalls

import (
	"context"
	"errors"
	"math/big"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
)

// internalPage is the largest page of the frame reader.
const internalPage = 256

// InternalCall is one non-root frame in the form of the internal transaction
// queries. Value is nil for a frame without one (STATICCALL). HasTarget is
// false for a creation that made no contract, and To is then the zero address.
type InternalCall struct {
	port.InternalTransaction
	HasTarget        bool
	Reverted         bool
	AncestorReverted bool
}

// InternalReader returns the frame reader of a store that answers the internal
// transaction queries from stored call frames: one in execution mode. Every
// other store answers them from its own table.
func InternalReader(store any) (port.ExecutionCallReader, bool) {
	if policy, ok := store.(port.ExecutionSnapshotPolicy); !ok || !policy.ExecutionSnapshotsEnabled() {
		return nil, false
	}
	reader, ok := store.(port.ExecutionCallReader)
	return reader, ok
}

// InternalCollected reports whether the calls of a transaction are stored. It
// is false for every transaction outside execution mode.
func InternalCollected(ctx context.Context, store any, tx common.Hash) (bool, error) {
	reader, ok := InternalReader(store)
	if !ok || tx == (common.Hash{}) {
		return false, nil
	}
	hash := execwire.Hash(tx)
	_, err := reader.ExecutionCalls(ctx, port.ExecutionCallQuery{Transaction: &hash, InternalOnly: true, Limit: 1})
	if errors.Is(err, port.ErrNotFound) {
		return false, nil
	}
	return err == nil, readFailure(err)
}

// InternalCalls lists the internal calls of a transaction in call order, from
// one snapshot of store. A transaction that is unknown, not yet visible or
// without collected calls has none. admit, when not nil, is given their number
// after the first page: its error ends the reading and is returned as it is.
func InternalCalls(ctx context.Context, store any, reader port.ExecutionCallReader, tx common.Hash, admit func(total uint32) error) ([]InternalCall, error) {
	calls := []InternalCall{}
	if tx == (common.Hash{}) {
		return calls, nil
	}
	hash := execwire.Hash(tx)
	var refused error
	err := port.WithQuerySnapshot(ctx, store, func(ctx context.Context) error {
		query := port.ExecutionCallQuery{Transaction: &hash, InternalOnly: true, Limit: internalPage}
		for {
			page, err := reader.ExecutionCalls(ctx, query)
			if errors.Is(err, port.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if admit != nil && query.After == 0 {
				if refused = admit(page.Total); refused != nil {
					return nil
				}
			}
			for _, f := range page.Frames {
				calls = append(calls, internalCall(tx, page.Ref.Height, len(calls), f))
			}
			// A block holds at most execwire.MaxCallFrames frames, which
			// bounds the pages.
			if page.Next == nil {
				return nil
			}
			query.After, query.Epoch, query.Hash = *page.Next, page.Epoch, page.Ref.Hash
		}
	})
	if err != nil {
		return nil, readFailure(err)
	}
	if refused != nil {
		return nil, refused
	}
	return calls, nil
}

// readFailure marks a failure to read the frames as one of the store, so that
// a client reads a fixed text and the log keeps the cause: the checks of the
// stored rows fail with errors of this module, whose texts would be answered.
// An ended request and the states a client waits out stay as they are.
func readFailure(err error) error {
	var marked *port.StoreError
	if err == nil || errors.As(err, &marked) {
		return err
	}
	for _, state := range []error{context.Canceled, context.DeadlineExceeded, port.ErrNotFound,
		port.ErrExecutionRewinding, port.ErrExecutionMaintenance, port.ErrExecutionUninitialized} {
		if errors.Is(err, state) {
			return err
		}
	}
	return &port.StoreError{Cause: err}
}

func internalCall(tx common.Hash, height uint64, index int, f port.ExecutionCall) InternalCall {
	call := InternalCall{
		InternalTransaction: port.InternalTransaction{
			TransactionHash: tx, BlockNumber: height, Index: index, Type: f.Type,
			From: common.Address(f.From), Gas: f.Gas, GasUsed: f.GasUsed,
			Input: f.Input, Output: f.Output, Error: f.Error, Depth: len(f.Path),
		},
		Reverted:         f.Reverted,
		AncestorReverted: f.AncestorReverted,
	}
	if f.To != nil {
		call.To, call.HasTarget = common.Address(*f.To), true
	}
	if f.Value != nil {
		call.Value = new(big.Int).SetBytes(f.Value[:])
	}
	return call
}
