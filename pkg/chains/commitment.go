package chains

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/ethereum/go-ethereum/trie"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// The header of a block commits to its transactions and receipts. The rules
// here recompute those values from block data, so that every source of blocks
// is held to the same ones.

// Commitment names a header value computed from the block's data.
type Commitment string

// The compared header values.
const (
	CommitmentTxRoot      Commitment = "tx_root"
	CommitmentGasUsed     Commitment = "gas_used"
	CommitmentBloom       Commitment = "bloom"
	CommitmentReceiptRoot Commitment = "receipt_root"
)

// ErrCommitmentMismatch means block data does not match its header.
var ErrCommitmentMismatch = errors.New("chains: block data does not match its header")

// The two causes of a gas_used mismatch, found in CommitmentError.Cause.
var (
	ErrDecreasingGas = errors.New("chains: cumulative receipt gas decreases")
	ErrGasUsedTotal  = errors.New("chains: receipt gas does not add up to the header gas used")
)

// ErrUnsupportedTxType means a block holds a transaction this version cannot
// encode, so it was not compared with its header. It is not a mismatch.
var ErrUnsupportedTxType = errors.New("chains: unsupported transaction type")

// UnsupportedTxTypeError is the refusal of a block with an unknown
// transaction type. It matches ErrUnsupportedTxType.
type UnsupportedTxTypeError struct {
	Number uint64
	Type   uint8
	TxHash common.Hash // as reported by the node
}

func (e *UnsupportedTxTypeError) Error() string {
	return fmt.Sprintf("chains: block %d: this version does not support transaction type %#02x (tx %s): "+
		"the chain needs a newer indexer or the node's answer is wrong; the block is tried again", e.Number, e.Type, e.TxHash.Hex())
}

// Is reports whether target is ErrUnsupportedTxType.
func (e *UnsupportedTxTypeError) Is(target error) bool { return target == ErrUnsupportedTxType }

// CommitmentError is one header value that the block data does not match. It
// matches ErrCommitmentMismatch.
type CommitmentError struct {
	Number     uint64
	Commitment Commitment
	Reason     string // computed and header values
	Cause      error  // ErrDecreasingGas, ErrGasUsedTotal or nil
}

func (e *CommitmentError) Error() string {
	return fmt.Sprintf("chains: block %d: %s does not match the header: %s", e.Number, e.Commitment, e.Reason)
}

// Is reports whether target is ErrCommitmentMismatch.
func (e *CommitmentError) Is(target error) bool { return target == ErrCommitmentMismatch }

// Unwrap returns the cause, which may be nil.
func (e *CommitmentError) Unwrap() error { return e.Cause }

func mismatch(number uint64, c Commitment, format string, args ...any) *CommitmentError {
	return &CommitmentError{Number: number, Commitment: c, Reason: fmt.Sprintf(format, args...)}
}

// encodedList is a list of already encoded items for types.DeriveSha.
type encodedList [][]byte

func (l encodedList) Len() int                           { return len(l) }
func (l encodedList) EncodeIndex(i int, w *bytes.Buffer) { w.Write(l[i]) }

// ListRoot is the header root of a list of encoded transactions, receipts or
// withdrawals. The items are only read. None may be empty: the trie leaves an
// empty item out.
func ListRoot(items [][]byte) common.Hash {
	return types.DeriveSha(encodedList(items), trie.NewStackTrie(nil))
}

// CheckTxRoot compares the root of the canonical transaction encodings with
// b.TxRoot.
func CheckTxRoot(b *model.Block, encoded [][]byte) error {
	if root := ListRoot(encoded); root != b.TxRoot {
		return mismatch(b.Number, CommitmentTxRoot, "computed %s, header %s", root.Hex(), b.TxRoot.Hex())
	}
	return nil
}

// CheckReceiptRoot compares the root of the consensus receipt encodings with
// b.ReceiptRoot.
func CheckReceiptRoot(b *model.Block, encoded [][]byte) error {
	if root := ListRoot(encoded); root != b.ReceiptRoot {
		return mismatch(b.Number, CommitmentReceiptRoot, "computed %s, header %s", root.Hex(), b.ReceiptRoot.Hex())
	}
	return nil
}

// CheckGasUsed requires cumulative receipt gas that never decreases and ends
// at b.GasUsed.
func CheckGasUsed(b *model.Block, rs []*model.Receipt) error {
	var gas uint64
	for i, r := range rs {
		if r == nil {
			return mismatch(b.Number, CommitmentGasUsed, "receipt %d is missing", i)
		}
		if r.CumulativeGasUsed < gas {
			e := mismatch(b.Number, CommitmentGasUsed, "cumulative gas of receipt %d is %d after %d", i, r.CumulativeGasUsed, gas)
			e.Cause = ErrDecreasingGas
			return e
		}
		gas = r.CumulativeGasUsed
	}
	if gas != b.GasUsed {
		e := mismatch(b.Number, CommitmentGasUsed, "computed %d, header %d", gas, b.GasUsed)
		e.Cause = ErrGasUsedTotal
		return e
	}
	return nil
}

// CheckBloom compares the union of the receipt blooms with b.Bloom.
func CheckBloom(b *model.Block, rs []*model.Receipt) error {
	var bloom types.Bloom
	for i, r := range rs {
		if r == nil {
			return mismatch(b.Number, CommitmentBloom, "receipt %d is missing", i)
		}
		if len(r.Bloom) != len(bloom) {
			return mismatch(b.Number, CommitmentBloom, "bloom of receipt %d has %d bytes", i, len(r.Bloom))
		}
		for j, x := range r.Bloom {
			bloom[j] |= x
		}
	}
	if !bytes.Equal(bloom[:], b.Bloom) {
		return mismatch(b.Number, CommitmentBloom, "%s", bloomDiff("computed", bloom[:], "header", b.Bloom))
	}
	return nil
}

// bloomDiff says where two blooms differ: written whole, the two would be
// over a thousand characters of one log line.
func bloomDiff(gotName string, got []byte, wantName string, want []byte) string {
	if len(got) != len(want) {
		return fmt.Sprintf("%s bloom has %d bytes, %s bloom %d", gotName, len(got), wantName, len(want))
	}
	first, n := -1, 0
	for i := range got {
		if got[i] != want[i] {
			if first < 0 {
				first = i
			}
			n++
		}
	}
	if first < 0 {
		return "the blooms are equal"
	}
	return fmt.Sprintf("%d of %d bytes differ, first byte %d: %s %#02x, %s %#02x",
		n, len(got), first, gotName, got[first], wantName, want[first])
}

// CheckLogsBloom requires every receipt's bloom to be the bloom of its logs.
// It links the logs to the header when the receipt root is not compared, as
// far as a bloom can: log data, count and order stay unchecked.
func CheckLogsBloom(rs []*model.Receipt) error {
	for i, r := range rs {
		if r == nil {
			return mismatch(0, CommitmentBloom, "receipt %d is missing", i)
		}
		var bloom types.Bloom
		for j, l := range r.Logs {
			if l == nil {
				return mismatch(r.BlockNumber, CommitmentBloom, "log %d of receipt %d is missing", j, i)
			}
			bloom.Add(l.Address.Bytes())
			for _, topic := range l.Topics {
				bloom.Add(topic.Bytes())
			}
		}
		if !bytes.Equal(bloom[:], r.Bloom) {
			return mismatch(r.BlockNumber, CommitmentBloom, "logs of receipt %d: %s", i, bloomDiff("computed", bloom[:], "receipt", r.Bloom))
		}
	}
	return nil
}

// maxTypeByte is the highest EIP-2718 transaction type.
const maxTypeByte = 0x7f

type consensusLog struct {
	Address common.Address
	Topics  []common.Hash
	Data    []byte
}

type consensusReceipt struct {
	Status            []byte
	CumulativeGasUsed uint64
	Bloom             types.Bloom
	Logs              []consensusLog
}

// EncodeReceipt returns the consensus encoding of r as a receipt of
// transaction type typ: rlp([status, cumulativeGasUsed, bloom, logs]), after
// the type byte for a typed transaction. It reads r's Status,
// CumulativeGasUsed, Bloom and the Address, Topics and Data of its logs, so a
// receipt decoder must fill them. go-ethereum's encoder is not used: it writes
// only the type byte of a type it does not know.
func EncodeReceipt(typ uint8, r *model.Receipt) ([]byte, error) {
	if typ > maxTypeByte {
		return nil, fmt.Errorf("chains: receipt type %#x is not a transaction type byte", typ)
	}
	if r == nil {
		return nil, errors.New("chains: nil receipt")
	}
	var out consensusReceipt
	switch r.Status {
	case model.ReceiptStatusSuccessful:
		out.Status = []byte{1}
	case model.ReceiptStatusFailed:
	default:
		return nil, fmt.Errorf("chains: receipt status %d is not 0 or 1", r.Status)
	}
	if len(r.Bloom) != len(out.Bloom) {
		return nil, fmt.Errorf("chains: receipt bloom has %d bytes", len(r.Bloom))
	}
	out.Bloom = types.Bloom(r.Bloom)
	out.CumulativeGasUsed = r.CumulativeGasUsed
	out.Logs = make([]consensusLog, len(r.Logs))
	for i, l := range r.Logs {
		if l == nil {
			return nil, fmt.Errorf("chains: receipt log %d is nil", i)
		}
		out.Logs[i] = consensusLog{Address: l.Address, Topics: l.Topics, Data: l.Data}
	}
	var buf bytes.Buffer
	if typ != types.LegacyTxType {
		buf.WriteByte(typ)
	}
	if err := rlp.Encode(&buf, &out); err != nil {
		return nil, fmt.Errorf("chains: encode receipt: %w", err)
	}
	return buf.Bytes(), nil
}

// CommitmentReport says what VerifyCommitments did not compare.
type CommitmentReport struct {
	Skipped      []Commitment
	UnknownTypes []uint8 // distinct, in block order
}

// CommitmentRules are the profile's choices for VerifyCommitments.
type CommitmentRules struct {
	// RefuseUnknownTxTypes refuses a block with a transaction that has no
	// known canonical encoding, instead of skipping the two roots.
	RefuseUnknownTxTypes bool
}

// VerifyCommitments compares block b and its receipts rs, one per
// transaction, with the header values held in b: tx_root, gas_used, bloom and
// receipt_root, in that order. Another number of receipts is a receipt_root
// mismatch. Block 0 without transactions may state any gas used.
//
// A transaction is unknown when it is Opaque or has no Raw encoding. When a
// block with one is not refused, the two roots are skipped and the logs are
// compared with their receipt's bloom instead. Neither b nor rs is modified.
func VerifyCommitments(b *model.Block, rs []*model.Receipt, rules CommitmentRules) (CommitmentReport, error) {
	var report CommitmentReport
	if b == nil {
		return report, errors.New("chains: nil block")
	}
	encoded := make([][]byte, len(b.Transactions))
	for i, tx := range b.Transactions {
		if tx == nil {
			return report, mismatch(b.Number, CommitmentTxRoot, "transaction %d is missing", i)
		}
		if !tx.Opaque && len(tx.Raw) > 0 {
			encoded[i] = tx.Raw
			continue
		}
		if rules.RefuseUnknownTxTypes {
			return report, &UnsupportedTxTypeError{Number: b.Number, Type: tx.Type, TxHash: tx.Hash}
		}
		report.Skipped = []Commitment{CommitmentTxRoot, CommitmentReceiptRoot}
		if !slices.Contains(report.UnknownTypes, tx.Type) {
			report.UnknownTypes = append(report.UnknownTypes, tx.Type)
		}
	}
	if len(rs) != len(b.Transactions) {
		return report, mismatch(b.Number, CommitmentReceiptRoot, "%d receipts for %d transactions", len(rs), len(b.Transactions))
	}
	roots := len(report.Skipped) == 0

	if roots {
		if err := CheckTxRoot(b, encoded); err != nil {
			return report, err
		}
	}
	// A genesis file may set gasUsed: without transactions it is not the
	// result of an execution.
	if b.Number != 0 || len(b.Transactions) != 0 {
		if err := CheckGasUsed(b, rs); err != nil {
			return report, err
		}
	}
	if err := CheckBloom(b, rs); err != nil {
		return report, err
	}
	if !roots {
		if err := CheckLogsBloom(rs); err != nil {
			var e *CommitmentError
			if errors.As(err, &e) {
				e.Number = b.Number // not the number the receipt reports
			}
			return report, err
		}
		return report, nil
	}
	receipts := make([][]byte, len(rs))
	for i, r := range rs {
		// CheckGasUsed has refused nil receipts.
		if r.Type != b.Transactions[i].Type {
			return report, mismatch(b.Number, CommitmentReceiptRoot, "receipt %d has type %#x, its transaction %#x", i, r.Type, b.Transactions[i].Type)
		}
		enc, err := EncodeReceipt(r.Type, r)
		if err != nil {
			return report, mismatch(b.Number, CommitmentReceiptRoot, "receipt %d: %v", i, err)
		}
		receipts[i] = enc
	}
	return report, CheckReceiptRoot(b, receipts)
}
