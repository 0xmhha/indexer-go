package feedelegation

import (
	"errors"
	"fmt"
	"math/big"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

var (
	// ErrMissingOption means a required option was not given. The capability
	// has no defaults for chain-specific behaviour.
	ErrMissingOption = errors.New("feedelegation: missing required option")
	// ErrConflictingOptions means Register was called again with options
	// that differ from the ones it was first registered with.
	ErrConflictingOptions = errors.New("feedelegation: already registered with different options")
	// ErrInvalidFeePayer is returned under the Reject policy for a
	// transaction whose fee payer signature is invalid or missing.
	ErrInvalidFeePayer = errors.New("feedelegation: invalid fee payer signature")
)

// InvalidFeePayerPolicy says what the decoder does with a transaction whose
// fee payer signature does not recover to the declared fee payer, or that
// declares no fee payer.
type InvalidFeePayerPolicy uint8

const (
	// AcceptAndMark decodes the transaction and sets FeeDelegation.Invalid,
	// for chains whose consensus included such transactions (StableNet
	// v1.0.0).
	AcceptAndMark InvalidFeePayerPolicy = iota + 1
	// Reject fails the decode with ErrInvalidFeePayer.
	Reject
)

// NoBaseFeeRule is the rule that gives the effective gas price of a fee
// delegation transaction in a block that has no base fee.
type NoBaseFeeRule uint8

const (
	// NoBaseFeeGasFeeCap uses the transaction's fee cap (go-wbft).
	NoBaseFeeGasFeeCap NoBaseFeeRule = iota + 1
	// NoBaseFeeMinTipFeeCap uses min(tip cap, fee cap), as a base fee of
	// zero gives (go-stablenet).
	NoBaseFeeMinTipFeeCap
)

// config holds the resolved options. It is comparable, so Register can tell
// whether a second call asks for the same capability.
type config struct {
	policy InvalidFeePayerPolicy
	rule   NoBaseFeeRule
}

// Option configures the capability.
type Option func(*config)

// WithInvalidFeePayerPolicy sets the invalid fee payer policy. Required.
func WithInvalidFeePayerPolicy(p InvalidFeePayerPolicy) Option {
	return func(c *config) { c.policy = p }
}

// WithNoBaseFeeRule sets the effective gas price rule of a block without a
// base fee. Required.
func WithNoBaseFeeRule(r NoBaseFeeRule) Option {
	return func(c *config) { c.rule = r }
}

func resolve(opts []Option) (config, error) {
	var c config
	for _, o := range opts {
		o(&c)
	}
	switch c.policy {
	case 0:
		return c, fmt.Errorf("%w: WithInvalidFeePayerPolicy", ErrMissingOption)
	case AcceptAndMark, Reject:
	default:
		return c, fmt.Errorf("feedelegation: unknown invalid fee payer policy %d", c.policy)
	}
	switch c.rule {
	case 0:
		return c, fmt.Errorf("%w: WithNoBaseFeeRule", ErrMissingOption)
	case NoBaseFeeGasFeeCap, NoBaseFeeMinTipFeeCap:
	default:
		return c, fmt.Errorf("feedelegation: unknown no-base-fee rule %d", c.rule)
	}
	return c, nil
}

// NoBaseFeeGasPrice returns the effective gas price of tx in a block without
// a base fee, under the configured rule. Transactions of other types keep
// their own gas price. The result is a new value.
//
// It returns nil, "unknown", when the field the rule needs is nil: the gas
// price of another type, or the fee cap of a fee delegation transaction.
// Callers store a nil effective gas price as absent, never as zero. A nil tip
// cap under NoBaseFeeMinTipFeeCap falls back to the fee cap, as the tip then
// cannot lower the price.
//
// Neither case is reachable from this package's decoders: the JSON decoder
// rejects a 0x16 object without maxPriorityFeePerGas or maxFeePerGas, the
// RLP decoder always allocates its integers, and geth-typed transactions
// carry all three fields. Only opaque transactions (evm.DecodeOpaque) can
// lack them, and they never reach the binary receipt path that calls this.
// The guards keep a hand-built or future model value from panicking.
func (c *Capability) NoBaseFeeGasPrice(tx *model.Transaction) *big.Int {
	if tx.Type != TxType {
		return cloneBig(tx.GasPrice)
	}
	if c.cfg.rule == NoBaseFeeMinTipFeeCap && tx.GasTipCap != nil && tx.GasFeeCap != nil &&
		tx.GasTipCap.Cmp(tx.GasFeeCap) < 0 {
		return new(big.Int).Set(tx.GasTipCap)
	}
	return cloneBig(tx.GasFeeCap)
}

// cloneBig returns a copy of v, or nil for nil.
func cloneBig(v *big.Int) *big.Int {
	if v == nil {
		return nil
	}
	return new(big.Int).Set(v)
}
