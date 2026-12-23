package jsonv2

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// Errors of the encoder. All of them are faults of the server's data or of
// the calling code, not of a request.
var (
	// ErrNilValue means a required model value is nil.
	ErrNilValue = errors.New("jsonv2: nil value")
	// ErrReceiptMismatch means a receipt was given with another transaction.
	ErrReceiptMismatch = errors.New("jsonv2: receipt belongs to another transaction")
	// ErrNegative means a quantity is negative.
	ErrNegative = errors.New("jsonv2: negative quantity")
	// ErrBloomSize means a logs bloom is longer than 256 bytes.
	ErrBloomSize = errors.New("jsonv2: logs bloom too long")
	// ErrNoJSONForm means a value carries an extension whose key was never
	// registered.
	ErrNoJSONForm = errors.New("jsonv2: extension has no JSON form")
	// ErrExtensionField means an extension wrote a name it may not.
	ErrExtensionField = errors.New("jsonv2: extension field not allowed")
	// ErrExtensionValue means an extension's value cannot be written as JSON.
	ErrExtensionValue = errors.New("jsonv2: invalid extension value")
)

// Location is where a transaction sits in the chain.
type Location struct {
	BlockHash   common.Hash
	BlockNumber uint64
	Index       uint
}

// BlockOptions selects how a block is written.
type BlockOptions struct {
	// FullTransactions writes transaction objects instead of hashes.
	FullTransactions bool
	// Receipts gives full transactions the price paid. It is empty or has one
	// entry per transaction, in order; a nil entry is a receipt the caller does
	// not have, and a fee market transaction then has no gasPrice. The eth_*
	// methods must pass them.
	Receipts []*model.Receipt
}

// Block writes b.
func Block(b *model.Block, o BlockOptions) (json.RawMessage, error) {
	if b == nil {
		return nil, fmt.Errorf("%w: block", ErrNilValue)
	}
	if o.FullTransactions && len(o.Receipts) != 0 && len(o.Receipts) != len(b.Transactions) {
		return nil, fmt.Errorf("%w: %d receipts for %d transactions", ErrReceiptMismatch, len(o.Receipts), len(b.Transactions))
	}
	w := newObject(1536)
	w.quantity("number", b.Number)
	w.hash("hash", b.Hash)
	w.hash("parentHash", b.ParentHash)
	var nonce [8]byte
	new(big.Int).SetUint64(b.Nonce).FillBytes(nonce[:])
	w.data("nonce", nonce[:])
	w.hash("sha3Uncles", b.UncleHash)
	w.bloom(b.Bloom)
	w.hash("transactionsRoot", b.TxRoot)
	w.hash("stateRoot", b.StateRoot)
	w.hash("receiptsRoot", b.ReceiptRoot)
	w.address("miner", b.Miner)
	w.number("difficulty", b.Difficulty)
	w.data("extraData", b.Extra)
	w.hash("mixHash", b.MixDigest)
	if b.Size != 0 {
		w.quantity("size", b.Size)
	}
	w.quantity("gasLimit", b.GasLimit)
	w.quantity("gasUsed", b.GasUsed)
	w.quantity("timestamp", b.Time)
	w.number("baseFeePerGas", b.BaseFee)
	w.optHash("withdrawalsRoot", b.WithdrawalsRoot)
	w.optQuantity("blobGasUsed", b.BlobGasUsed)
	w.optQuantity("excessBlobGas", b.ExcessBlobGas)
	w.optHash("parentBeaconBlockRoot", b.ParentBeaconRoot)
	w.optHash("requestsHash", b.RequestsHash)
	w.array("transactions", len(b.Transactions), func(i int) ([]byte, error) {
		tx := b.Transactions[i]
		if tx == nil {
			return nil, fmt.Errorf("%w: transaction", ErrNilValue)
		}
		if !o.FullTransactions {
			return appendData(nil, tx.Hash[:]), nil
		}
		var r *model.Receipt
		if len(o.Receipts) != 0 {
			r = o.Receipts[i]
		}
		// The index is at most the number of transactions.
		return Transaction(tx, &Location{BlockHash: b.Hash, BlockNumber: b.Number, Index: uint(i)}, r)
	})
	w.hashes("uncles", b.Uncles)
	if b.Withdrawals != nil {
		w.array("withdrawals", len(b.Withdrawals), func(i int) ([]byte, error) {
			v := b.Withdrawals[i]
			item := newObject(128)
			item.quantity("index", v.Index)
			item.quantity("validatorIndex", v.Validator)
			item.address("address", v.Address)
			item.quantity("amount", v.Amount)
			return item.close()
		})
	}
	w.extensions(b.Ext)
	return w.close()
}

// Transaction writes a transaction. at is its place in the chain; nil is a
// transaction in no block, whose blockHash, blockNumber and transactionIndex
// are null.
//
// The gasPrice of types 0 and 1 is the signed one, which on some chains
// differs from the price paid (effectiveGasPrice of the receipt). For the
// other types a mined transaction has the price paid, from its receipt, and no
// gasPrice without one: chains derive it in their own ways. A pending one has
// the fee cap, as go-ethereum answers.
func Transaction(tx *model.Transaction, at *Location, r *model.Receipt) (json.RawMessage, error) {
	if tx == nil {
		return nil, fmt.Errorf("%w: transaction", ErrNilValue)
	}
	if r != nil && r.TxHash != tx.Hash {
		return nil, fmt.Errorf("%w: receipt of %s, transaction %s", ErrReceiptMismatch, r.TxHash, tx.Hash)
	}
	// The two Ethereum types without fee caps. go-ethereum conversions fill
	// the caps of these with the gas price, so nil cannot tell them apart.
	typed := tx.Type != types.LegacyTxType
	feeMarket := typed && tx.Type != types.AccessListTxType
	gasPrice := tx.GasPrice
	switch {
	case !feeMarket:
	case at == nil:
		gasPrice = tx.GasFeeCap
	case r != nil:
		gasPrice = r.EffectiveGasPrice
	default:
		gasPrice = nil
	}

	w := newObject(1024 + 2*len(tx.Input))
	if at == nil {
		w.null("blockHash")
		w.null("blockNumber")
	} else {
		w.hash("blockHash", at.BlockHash)
		w.quantity("blockNumber", at.BlockNumber)
	}
	w.address("from", tx.From)
	w.quantity("gas", tx.Gas)
	w.number("gasPrice", gasPrice)
	if feeMarket {
		w.number("maxFeePerGas", tx.GasFeeCap)
		w.number("maxPriorityFeePerGas", tx.GasTipCap)
	}
	w.number("maxFeePerBlobGas", tx.BlobFeeCap)
	w.hash("hash", tx.Hash)
	w.data("input", tx.Input)
	w.quantity("nonce", tx.Nonce)
	w.optAddress("to", tx.To)
	if at == nil {
		w.null("transactionIndex")
	} else {
		w.quantity("transactionIndex", uint64(at.Index))
	}
	w.number("value", tx.Value)
	w.quantity("type", uint64(tx.Type))
	// An opaque transaction's lists were never read, so they are unknown.
	if typed && !tx.Opaque {
		w.array("accessList", len(tx.AccessList), func(i int) ([]byte, error) {
			item := newObject(128)
			item.address("address", tx.AccessList[i].Address)
			item.hashes("storageKeys", tx.AccessList[i].StorageKeys)
			return item.close()
		})
	}
	w.number("chainId", tx.ChainID)
	if tx.BlobFeeCap != nil || len(tx.BlobHashes) != 0 {
		w.hashes("blobVersionedHashes", tx.BlobHashes)
	}
	if len(tx.AuthList) != 0 {
		w.array("authorizationList", len(tx.AuthList), func(i int) ([]byte, error) {
			return authorization(&tx.AuthList[i])
		})
	}
	w.number("v", tx.Signature.V)
	w.number("r", tx.Signature.R)
	w.number("s", tx.Signature.S)
	if v := tx.Signature.V; typed && !tx.Opaque && v != nil && v.IsUint64() && v.Uint64() <= 1 {
		w.quantity("yParity", v.Uint64())
	}
	w.extensions(tx.Ext)
	return w.close()
}

func authorization(a *model.SetCodeAuthorization) ([]byte, error) {
	w := newObject(256)
	w.number("chainId", a.ChainID)
	w.address("address", a.Address)
	w.quantity("nonce", a.Nonce)
	w.quantity("yParity", uint64(a.V))
	w.number("r", a.R)
	w.number("s", a.S)
	return w.close()
}

// Receipt writes the receipt of tx, which gives it from and to.
//
// r must be a whole receipt. The receipts that declared mode ingestion builds
// hold logs only, with a gas used of zero and an assumed status, and must not
// be passed here.
func Receipt(r *model.Receipt, tx *model.Transaction) (json.RawMessage, error) {
	if r == nil || tx == nil {
		return nil, fmt.Errorf("%w: receipt and its transaction", ErrNilValue)
	}
	if r.TxHash != tx.Hash {
		return nil, fmt.Errorf("%w: receipt of %s, transaction %s", ErrReceiptMismatch, r.TxHash, tx.Hash)
	}
	w := newObject(1536)
	w.hash("transactionHash", r.TxHash)
	w.quantity("transactionIndex", uint64(r.TxIndex))
	w.hash("blockHash", r.BlockHash)
	w.quantity("blockNumber", r.BlockNumber)
	w.address("from", tx.From)
	w.optAddress("to", tx.To)
	w.quantity("cumulativeGasUsed", r.CumulativeGasUsed)
	w.quantity("gasUsed", r.GasUsed)
	w.optAddress("contractAddress", r.ContractAddress)
	w.array("logs", len(r.Logs), func(i int) ([]byte, error) { return Log(r.Logs[i]) })
	w.bloom(r.Bloom)
	w.quantity("type", uint64(r.Type))
	w.quantity("status", r.Status)
	w.number("effectiveGasPrice", r.EffectiveGasPrice)
	// Only a blob transaction uses blob gas.
	if r.BlobGasUsed != 0 {
		w.quantity("blobGasUsed", r.BlobGasUsed)
	}
	w.number("blobGasPrice", r.BlobGasPrice)
	w.extensions(r.Ext)
	return w.close()
}

// Log writes one log, as a receipt, a log query and a removed log event
// carry it.
func Log(l *model.Log) (json.RawMessage, error) {
	if l == nil {
		return nil, fmt.Errorf("%w: log", ErrNilValue)
	}
	w := newObject(512 + 2*len(l.Data))
	w.address("address", l.Address)
	w.hashes("topics", l.Topics)
	w.data("data", l.Data)
	w.quantity("blockNumber", l.BlockNumber)
	w.hash("transactionHash", l.TxHash)
	w.quantity("transactionIndex", uint64(l.TxIndex))
	w.hash("blockHash", l.BlockHash)
	w.quantity("logIndex", uint64(l.Index))
	w.boolean("removed", l.Removed)
	return w.close()
}

// bloom writes logsBloom padded to 256 bytes. A missing bloom is unknown and
// left out.
func (o *object) bloom(v []byte) {
	switch {
	case len(v) == 0:
	case len(v) > types.BloomByteLength:
		o.fail(fmt.Errorf("%w: %d bytes", ErrBloomSize, len(v)))
	default:
		bloom := types.BytesToBloom(v)
		o.data("logsBloom", bloom[:])
	}
}
