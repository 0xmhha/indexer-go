package evm

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// The decoder hooks below are called from several goroutines at once
// (blocks and receipts are decoded in parallel), so each must be safe for
// concurrent use. A hook that returns no error returns a non-nil value, and
// passing a nil hook to an option is a programming error.

// HeaderDecoder decodes the consensus (RLP) encoding of a block header into a
// header-only model block: header fields, extensions and Hash are set, while
// Transactions, Uncles, Withdrawals and Size are left for the body decoder.
// The decoder owns the hash rule of its layout. A chain whose header cannot
// be read as the upstream layout with optional suffix fields (WEMIX puts
// four fields between BaseFee and WithdrawalsHash) replaces it.
type HeaderDecoder func(raw []byte) (*model.Block, error)

// BodyDecoder completes b, which holds the decoded header, from the
// consensus encoding of the block body: it sets Uncles, Withdrawals,
// Transactions and Size. header is the encoded header (Size covers header and
// body). Transactions need their BlockHash, BlockNumber and Index set. A
// decoder of type 4 (EIP-7702) transactions must fill AuthList: the account
// abstraction features read the authorizations from it and do not decode Raw
// again.
type BodyDecoder func(b *model.Block, header, body []byte) error

// ReceiptDecoder decodes one receipt object of an eth_getBlockReceipts
// response. Errors are wrapped with the receipt's index by the caller.
type ReceiptDecoder func(raw json.RawMessage) (*model.Receipt, error)

// BinaryReceiptDecoder decodes the consensus encoding of one receipt, without
// its type byte. It returns only what the encoding carries: Status,
// CumulativeGasUsed, Bloom and Logs with Address, Topics and Data. DeriveReceipts
// adds the transaction, block and log position fields.
type BinaryReceiptDecoder func(enc []byte) (*model.Receipt, error)

// BlobSchedule returns the blob gas price of block b. ok is false when the
// schedule does not know the block's fork; the price is then left nil.
type BlobSchedule func(b *model.Block) (price *big.Int, ok bool)

// WithHeaderDecoder replaces the decoding of consensus header encodings
// (default: the upstream layout with the known suffix fields). It covers the
// RLP path only: JSON blocks from RPC (DecodeBlock) and uncle hashes still use
// the profile's header hasher.
func WithHeaderDecoder(d HeaderDecoder) Option {
	return func(p *Profile) { p.headerDecoder = d }
}

// WithBodyDecoder replaces the decoding of consensus block bodies (default:
// transactions, uncles and optional withdrawals of the upstream layout).
func WithBodyDecoder(d BodyDecoder) Option {
	return func(p *Profile) { p.bodyDecoder = d }
}

// WithReceiptDecoder replaces the decoding of JSON receipts (default:
// go-ethereum's receipt JSON). The decoder fills Type, Status,
// CumulativeGasUsed, Bloom and the Address, Topics and Data of the logs: a
// block read over RPC is compared with its header through them. The receipt
// and logs it returns belong to the caller, which writes their positions into
// them, so they must not be shared.
func WithReceiptDecoder(d ReceiptDecoder) Option {
	return func(p *Profile) { p.receiptDecoder = d }
}

// WithBinaryReceiptDecoder replaces the decoding of consensus receipts
// (default: the upstream receipt layout).
func WithBinaryReceiptDecoder(d BinaryReceiptDecoder) Option {
	return func(p *Profile) { p.binaryReceiptDecoder = d }
}

// WithBlobSchedule supplies the blob gas price that binary receipt
// derivation sets on blob transactions. Without it the price stays nil: it
// depends on the chain's blob schedule, which block data does not carry.
func WithBlobSchedule(s BlobSchedule) Option {
	return func(p *Profile) { p.blobSchedule = s }
}

// defaultHeaderDecoder reads the upstream header layout with the known suffix
// fields and hashes it with the profile's rule.
func (p *Profile) defaultHeaderDecoder(raw []byte) (*model.Block, error) {
	h, fields, err := p.decodeHeader(raw)
	if err != nil {
		return nil, err
	}
	if _, err := headerNumber(h); err != nil {
		return nil, err
	}
	b := headerToModel(h)
	b.Hash, err = p.hashHeader(h, fields)
	if err != nil {
		return nil, err
	}
	if fields != nil {
		b.Ext.Set(headerFieldsKey, fields)
	}
	return b, nil
}

// defaultBodyDecoder reads the upstream body: transactions, uncles and,
// from Shanghai, withdrawals.
func (p *Profile) defaultBodyDecoder(b *model.Block, header, body []byte) error {
	content, rest, err := rlp.SplitList(body)
	if err != nil || len(rest) != 0 {
		return fmt.Errorf("evm: block %d: body is not an RLP list", b.Number)
	}
	parts, err := splitItems(content)
	if err != nil || len(parts) < 2 || len(parts) > 3 {
		return fmt.Errorf("evm: block %d: body has %d parts: %v", b.Number, len(parts), err)
	}
	b.Size = uint64(rlp.ListSize(uint64(len(header) + len(content))))

	var uncles []*types.Header
	if err := rlp.DecodeBytes(parts[1], &uncles); err != nil {
		return fmt.Errorf("evm: block %d uncles: %w", b.Number, err)
	}
	b.Uncles = make([]common.Hash, len(uncles))
	for i, u := range uncles {
		b.Uncles[i] = p.headerHash(u)
	}
	if len(parts) == 3 {
		var ws []*types.Withdrawal
		if err := rlp.DecodeBytes(parts[2], &ws); err != nil {
			return fmt.Errorf("evm: block %d withdrawals: %w", b.Number, err)
		}
		b.Withdrawals = make([]model.Withdrawal, 0, len(ws))
		for _, w := range ws {
			b.Withdrawals = append(b.Withdrawals, model.Withdrawal{Index: w.Index, Validator: w.Validator, Address: w.Address, Amount: w.Amount})
		}
	}

	txList, _, err := rlp.SplitList(parts[0])
	if err != nil {
		return fmt.Errorf("evm: block %d transactions: %w", b.Number, err)
	}
	encs, err := txEncodings(txList)
	if err != nil {
		return fmt.Errorf("evm: block %d transactions: %w", b.Number, err)
	}
	txs := make([]*model.Transaction, len(encs))
	err = parallelFor(len(encs), func(i int) error {
		tx, err := p.decodeTxBinary(encs[i])
		if err != nil {
			return fmt.Errorf("tx %d: %w", i, err)
		}
		tx.BlockHash, tx.BlockNumber, tx.Index = b.Hash, b.Number, uint(i)
		txs[i] = tx
		return nil
	})
	if err != nil {
		return fmt.Errorf("evm: block %d %w", b.Number, err)
	}
	b.Transactions = txs
	return nil
}

// postStateLength is the size of the state root a pre-Byzantium receipt
// carries in place of a status.
const postStateLength = common.HashLength

// defaultReceiptDecoder reads go-ethereum's receipt JSON. A receipt with a
// post-state root and no status (a block before Byzantium) fails with
// ErrPreByzantiumReceipt; reading it would store Status 0.
func defaultReceiptDecoder(raw json.RawMessage) (*model.Receipt, error) {
	if isNullEntry(raw) {
		return nil, errors.New("null entry in receipts")
	}
	var r types.Receipt
	if err := r.UnmarshalJSON(raw); err != nil {
		return nil, err
	}
	var fields struct {
		Status *hexutil.Uint64 `json:"status"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if fields.Status == nil {
		if len(r.PostState) > 0 {
			return nil, fmt.Errorf("%w: root %#x", ErrPreByzantiumReceipt, r.PostState)
		}
		return nil, errors.New("receipt has neither status nor root")
	}
	for i, l := range r.Logs {
		if l == nil {
			return nil, fmt.Errorf("logs[%d] is null", i)
		}
	}
	return gethconv.ReceiptFromGeth(&r), nil
}

// defaultBinaryReceiptDecoder reads the upstream consensus receipt. The first
// field is a status (one byte 0x01 for success, empty for failure) or, before
// Byzantium, a 32-byte state root, which fails with ErrPreByzantiumReceipt.
func defaultBinaryReceiptDecoder(enc []byte) (*model.Receipt, error) {
	var dec receiptRLP
	if err := rlp.DecodeBytes(enc, &dec); err != nil {
		return nil, err
	}
	r := &model.Receipt{
		CumulativeGasUsed: dec.CumulativeGasUsed,
		Bloom:             dec.Bloom.Bytes(),
		Logs:              make([]*model.Log, 0, len(dec.Logs)),
	}
	switch {
	case len(dec.PostStateOrStatus) == postStateLength:
		return nil, fmt.Errorf("%w: root %#x", ErrPreByzantiumReceipt, dec.PostStateOrStatus)
	case len(dec.PostStateOrStatus) == 0:
		r.Status = types.ReceiptStatusFailed
	case len(dec.PostStateOrStatus) == 1 && dec.PostStateOrStatus[0] == 1:
		r.Status = types.ReceiptStatusSuccessful
	case len(dec.PostStateOrStatus) == 1:
		return nil, fmt.Errorf("receipt status byte %#02x, want empty or 0x01", dec.PostStateOrStatus[0])
	default:
		return nil, fmt.Errorf("receipt status field is %d bytes, want 0, 1 or %d", len(dec.PostStateOrStatus), postStateLength)
	}
	for _, l := range dec.Logs {
		r.Logs = append(r.Logs, &model.Log{Address: l.Address, Topics: l.Topics, Data: l.Data})
	}
	return r, nil
}
