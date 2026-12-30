package celrule

import (
	"context"
	"errors"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
)

// MaxWindowBlocks is the largest window of a rule.
const MaxWindowBlocks = 1000

// Metric is a number a block has. A rule names one by its constant string.
type Metric string

// The metrics. Each is read from columns of the core tables, one row per
// transaction of the window at most.
const (
	MetricTxCount       Metric = "tx_count"        // transactions
	MetricFailedTxCount Metric = "failed_tx_count" // transactions that failed
	MetricGasUsed       Metric = "gas_used"        // gas the transactions used
	MetricNativeValue   Metric = "native_value"    // wei moved by successful transactions
)

var metrics = []Metric{MetricTxCount, MetricFailedTxCount, MetricGasUsed, MetricNativeValue}

// Block is the block under evaluation.
type Block struct {
	Number uint64
	Hash   common.Hash
	Time   uint64
}

// Series is a metric of a block and of the blocks of its window.
type Series struct {
	// Current is nil when the store lacks a value of a row of the block.
	Current *big.Int
	// Window holds the blocks before the block, oldest first. It is shorter
	// than asked for only when it begins at the first stored block.
	Window []*big.Int
}

// WindowSource reads the windows of rules. Both methods take the block under
// evaluation and a window of 1 to MaxWindowBlocks blocks before it, as the
// package documentation says, and read no later block. They return
// ErrMissingBlocks, ErrBlockChanged, ErrMissingValue or ErrReadLimit for what
// they cannot answer.
type WindowSource interface {
	// Series returns metric m of block at and of its window.
	Series(ctx context.Context, at Block, m Metric, blocks uint64) (Series, error)
	// TxCount returns the number of transactions of the window of at that
	// subject sent or received.
	TxCount(ctx context.Context, at Block, subject common.Address, blocks uint64) (uint64, error)
}

// Errors of an evaluation, besides port.ErrQueryTimeout and those of the
// context. Their texts are written for the caller of a rule.
var (
	ErrArgument       = errors.New("invalid argument of a rule function")
	ErrDivisionByZero = errors.New("the rule divides by zero")
	ErrCostLimit      = errors.New("the rule costs too much to evaluate")
	ErrEval           = errors.New("the rule could not be evaluated")
	ErrMissingBlocks  = errors.New("blocks of the window are not stored")
	ErrBlockChanged   = errors.New("the evaluated block is not the stored one")
	ErrMissingValue   = errors.New("the store lacks a value of a row in the window")
	ErrReadLimit      = errors.New("the rule reads too much")
	ErrRead           = errors.New("window read failed")
)

// readError is a failure of the source that is not one of the errors above.
// Its text says nothing of the store; Unwrap gives the cause to the log.
type readError struct{ cause error }

func (e *readError) Error() string   { return ErrRead.Error() }
func (e *readError) Unwrap() []error { return []error{ErrRead, e.cause} }

// FixedText keeps the text for internal/publicerror.
func (e *readError) FixedText() {}
