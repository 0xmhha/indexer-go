package stablenet

import (
	"encoding/json"
	"fmt"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/chains/capabilities/feedelegation"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// FeeDelegationTxType is StableNet's fee delegation transaction type
// (0x16). The format lives in pkg/chains/capabilities/feedelegation.
const FeeDelegationTxType = feedelegation.TxType

// FeeDelegation is the fee-payer part of a fee delegation transaction.
type FeeDelegation = feedelegation.FeeDelegation

// feeDelegationCapability is StableNet's fee delegation capability.
// go-stablenet v1.0.0 checked the fee payer signature only in the transaction
// pool, so blocks of that era hold transactions with an invalid one: they are
// accepted and marked. Without a base fee the gas price is min(tip cap, fee
// cap), as go-stablenet gives with a base fee of zero (core/types/tx_fee_delegation.go).
// Official networks activate London at genesis and never take this branch.
var feeDelegationCapability = mustFeeDelegation()

func mustFeeDelegation() *feedelegation.Capability {
	c, err := feedelegation.Register(
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeMinTipFeeCap),
	)
	if err != nil {
		panic(fmt.Sprintf("stablenet: fee delegation capability: %v", err))
	}
	return c
}

// InvalidFeePayerSignatures returns how many fee delegation transactions
// with an invalid fee payer signature were decoded by this process.
func InvalidFeePayerSignatures() uint64 { return feedelegation.InvalidFeePayerSignatures() }

// FeeDelegationOf returns the fee delegation data of tx, if it has any.
func FeeDelegationOf(tx *model.Transaction) (*FeeDelegation, bool) { return feedelegation.Of(tx) }

// FeePayerOf returns the account that pays gas for tx: the fee payer of a fee
// delegation transaction, otherwise the sender.
func FeePayerOf(tx *model.Transaction) common.Address { return feedelegation.PayerOf(tx) }

// DecodeFeeDelegationTx decodes a type 0x16 transaction object from an RPC
// response, verifying its hash, sender and fee payer.
func DecodeFeeDelegationTx(raw json.RawMessage) (*model.Transaction, error) {
	return feeDelegationCapability.DecodeTx(raw)
}

// DecodeFeeDelegationTxBinary decodes the canonical encoding of a type 0x16
// transaction (0x16 || rlp(...)), recovering its sender and checking its fee
// payer signature.
func DecodeFeeDelegationTxBinary(enc []byte) (*model.Transaction, error) {
	return feeDelegationCapability.DecodeBinary(enc)
}
