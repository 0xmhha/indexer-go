package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/execwire"
	"github.com/0xmhha/indexer-go/pkg/ai"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/mcp"
)

// The read limit of calls and the bytes of each blob a bundle shows.
const (
	maxCalls     = 64
	inputPreview = 256
	dataPreview  = 128
	callPreview  = 64
	maxTopics    = 4
)

// CallState says whether the calls inside a transaction are there to read.
type CallState string

// The call states.
const (
	CallsCollected    CallState = "collected"
	CallsNotCollected CallState = "not_collected"
)

// TransactionDetail is one transaction.
type TransactionDetail struct {
	Hash       common.Hash     `json:"hash"`
	Block      uint64          `json:"block"`
	BlockHash  common.Hash     `json:"block_hash"`
	Index      uint64          `json:"index"`
	Type       uint8           `json:"type"`
	Nonce      uint64          `json:"nonce"`
	From       common.Address  `json:"from"`
	To         *common.Address `json:"to,omitempty"`
	Value      ai.Amount       `json:"value,omitempty"`
	Gas        uint64          `json:"gas"`
	GasPrice   ai.Amount       `json:"gas_price,omitempty"`
	GasTipCap  ai.Amount       `json:"gas_tip_cap,omitempty"`
	GasFeeCap  ai.Amount       `json:"gas_fee_cap,omitempty"`
	Selector   ai.Code         `json:"method_selector,omitempty"`
	Input      Blob            `json:"input"`
	AccessList int             `json:"access_list_entries,omitempty"`
	AuthList   int             `json:"authorizations,omitempty"`
	BlobHashes int             `json:"blob_hashes,omitempty"`
}

// ReceiptSummary is the outcome of a transaction.
type ReceiptSummary struct {
	Status            ai.TxStatus     `json:"status"`
	GasUsed           uint64          `json:"gas_used"`
	EffectiveGasPrice ai.Amount       `json:"effective_gas_price,omitempty"`
	ExecutionFee      ai.Amount       `json:"execution_fee,omitempty"`
	Created           *common.Address `json:"created_contract,omitempty"`
}

// LogEntry is one event log.
type LogEntry struct {
	Index   uint           `json:"log_index"`
	Address common.Address `json:"address"`
	Topics  []common.Hash  `json:"topics"`
	Data    Blob           `json:"data"`
}

// Call is one call of a transaction's execution. A value of a reverted or
// delegate call moved nothing.
type Call struct {
	Ordinal  uint32          `json:"ordinal"`
	Depth    int             `json:"depth"`
	Type     ai.Untrusted    `json:"type"`
	From     common.Address  `json:"from"`
	To       *common.Address `json:"to,omitempty"`
	Value    ai.Amount       `json:"value,omitempty"`
	GasUsed  uint64          `json:"gas_used"`
	Input    Blob            `json:"input"`
	Error    *ai.Untrusted   `json:"error,omitempty"`
	Internal bool            `json:"internal,omitempty"`
	Reverted bool            `json:"reverted,omitempty"`
}

// Calls are the calls of a transaction. Without the state "collected" nothing
// is known about them.
type Calls struct {
	State   CallState `json:"state"`
	Total   *int      `json:"total,omitempty"`
	Items   []Call    `json:"items,omitempty"`
	Omitted int       `json:"omitted,omitempty"`
}

// Bundle is a transaction with its receipt, logs and calls. ReceiptState says
// why there is no receipt; the logs are then unknown and have no count.
type Bundle struct {
	Head
	Transaction  *TransactionDetail `json:"transaction,omitempty"`
	Receipt      *ReceiptSummary    `json:"receipt,omitempty"`
	ReceiptState ai.Reason          `json:"receipt_state,omitempty"`
	Logs         []LogEntry         `json:"logs,omitempty"`
	LogCount     *int               `json:"log_count,omitempty"`
	OmittedLogs  int                `json:"omitted_logs,omitempty"`
	Calls        *Calls             `json:"calls,omitempty"`
}

type bundleArguments struct {
	Hash string `json:"hash"`
}

func (s *set) bundle(ctx context.Context, hash common.Hash) (Bundle, error) {
	var out Bundle
	err := s.read(ctx, func(ctx context.Context, v view) error {
		out = Bundle{Head: v.head}
		if !v.indexed {
			return nil
		}
		var tx *model.Transaction
		var location *port.TxLocation
		err := s.query(ctx, func(ctx context.Context) (err error) {
			tx, location, err = s.store.GetTransaction(ctx, hash)
			return err
		})
		if errors.Is(err, port.ErrNotFound) || err == nil && location.BlockHeight > v.head.Height {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read the transaction: %w", err)
		}
		out.Found, out.Transaction = true, detail(hash, tx, location)

		receipt, err := s.receipt(ctx, hash, location)
		if err != nil {
			return err
		}
		var logs []LogEntry
		logCount := 0
		if receipt == nil {
			out.ReceiptState = ai.ReasonNotRecorded
		} else {
			out.Receipt = summary(tx, receipt)
			logCount = len(receipt.Logs)
			out.LogCount = &logCount
			logs = entries(receipt.Logs)
		}
		calls, err := s.calls(ctx, hash, location.BlockHeight)
		if err != nil {
			return err
		}

		// Logs and calls take turns, so that neither pushes the other out.
		whole := out
		out, err = fit(s, len(logs)+len(calls.Items), func(k int) Bundle {
			nLogs := min(len(logs), max((k+1)/2, k-len(calls.Items)))
			cut, shown := whole, *calls
			cut.Logs, cut.OmittedLogs = logs[:nLogs], logCount-nLogs
			shown.Items = calls.Items[:k-nLogs]
			if calls.Total != nil {
				shown.Omitted = *calls.Total - len(shown.Items)
			}
			cut.Calls = &shown
			return cut
		})
		return err
	})
	return out, err
}

// receipt is the receipt of the transaction at location, nil when the store
// has none of that block.
func (s *set) receipt(ctx context.Context, hash common.Hash, location *port.TxLocation) (*model.Receipt, error) {
	var receipt *model.Receipt
	err := s.query(ctx, func(ctx context.Context) (err error) {
		receipt, err = s.store.GetReceipt(ctx, hash)
		return err
	})
	switch {
	case errors.Is(err, port.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read the receipt: %w", err)
	}
	// Without a snapshot a reorganization can leave another block's receipt.
	if receipt.BlockHash != (common.Hash{}) && receipt.BlockHash != location.BlockHash {
		return nil, nil
	}
	return receipt, nil
}

func detail(hash common.Hash, tx *model.Transaction, location *port.TxLocation) *TransactionDetail {
	return &TransactionDetail{Hash: hash, Block: location.BlockHeight, BlockHash: location.BlockHash,
		Index: location.TxIndex, Type: tx.Type, Nonce: tx.Nonce, From: tx.From, To: tx.To, Value: amount(tx.Value),
		Gas: tx.Gas, GasPrice: amount(tx.GasPrice), GasTipCap: amount(tx.GasTipCap), GasFeeCap: amount(tx.GasFeeCap),
		Selector: selector(tx), Input: blob(tx.Input, inputPreview), AccessList: len(tx.AccessList),
		AuthList: len(tx.AuthList), BlobHashes: len(tx.BlobHashes)}
}

func summary(tx *model.Transaction, receipt *model.Receipt) *ReceiptSummary {
	out := &ReceiptSummary{Status: ai.StatusFailed, GasUsed: receipt.GasUsed}
	if receipt.Status == model.ReceiptStatusSuccessful {
		out.Status = ai.StatusSuccess
		if tx.To == nil {
			out.Created = receipt.ContractAddress
		}
	}
	if price := receipt.EffectiveGasPrice; price != nil {
		out.EffectiveGasPrice = amount(price)
		out.ExecutionFee = amount(new(big.Int).Mul(price, new(big.Int).SetUint64(receipt.GasUsed)))
	}
	return out
}

func entries(logs []*model.Log) []LogEntry {
	out := make([]LogEntry, 0, min(len(logs), maxListed))
	for _, log := range logs {
		if len(out) == maxListed {
			break
		}
		if log != nil {
			out = append(out, LogEntry{Index: log.Index, Address: log.Address,
				Topics: log.Topics[:min(len(log.Topics), maxTopics)], Data: blob(log.Data, dataPreview)})
		}
	}
	return out
}

// calls reads the calls of a transaction. Only a store in execution mode
// collects them.
func (s *set) calls(ctx context.Context, hash common.Hash, height uint64) (*Calls, error) {
	out := &Calls{State: CallsNotCollected}
	reader, ok := s.store.(port.ExecutionCallReader)
	if !ok || !s.executionMode() {
		return out, nil
	}
	tx := execwire.Hash(hash)
	var page port.ExecutionCallPage
	err := s.query(ctx, func(ctx context.Context) (err error) {
		page, err = reader.ExecutionCalls(ctx, port.ExecutionCallQuery{Height: height, Transaction: &tx, Limit: maxCalls})
		return err
	})
	switch {
	case errors.Is(err, port.ErrNotFound):
		return out, nil
	case err != nil:
		return nil, fmt.Errorf("read the calls: %w", err)
	}
	total := int(page.Total)
	out.State, out.Total = CallsCollected, &total
	for _, frame := range page.Frames {
		out.Items = append(out.Items, callOf(frame))
	}
	return out, nil
}

func callOf(f port.ExecutionCall) Call {
	out := Call{Ordinal: f.Ordinal, Depth: len(f.Path), Type: ai.NewUntrusted(f.Type), From: common.Address(f.From),
		GasUsed: f.GasUsed, Input: blob(f.Input, callPreview), Internal: f.Internal,
		Reverted: f.Reverted || f.AncestorReverted}
	if f.To != nil {
		to := common.Address(*f.To)
		out.To = &to
	}
	if f.Value != nil {
		out.Value = amount(new(big.Int).SetBytes(f.Value[:]))
	}
	if f.Error != "" {
		text := ai.NewUntrusted(f.Error)
		out.Error = &text
	}
	return out
}

func (s *set) bundleTool() mcp.Tool {
	return tool{
		spec: mcp.ToolSpec{Name: "indexer_get_tx_bundle", Title: "Transaction with receipt, logs and calls",
			Description: "One indexed transaction with its receipt, event logs and, where the indexer collects them, " +
				"the calls of its execution.",
			Input: object(map[string]*mcp.Schema{"hash": hashSchema("Transaction hash.")}, "hash")},
		run: func(ctx context.Context, raw json.RawMessage) (any, error) {
			args, err := decode[bundleArguments](raw)
			if err != nil {
				return nil, err
			}
			return s.bundle(ctx, common.HexToHash(args.Hash))
		},
	}
}
