package feedelegation

import (
	"fmt"
	"math/big"
	"sync/atomic"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/rlp"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// TxType is the transaction type of a fee delegation transaction.
const TxType = 0x16

// ExtensionName is the name written with the stored fee delegation
// extension. It is part of the storage format: renaming it needs a data
// migration.
const ExtensionName = "stablenet.fee_delegation"

// FeeDelegation is the fee-payer part of a fee delegation transaction.
type FeeDelegation struct {
	FeePayer   common.Address // the account that paid the gas
	V, R, S    *big.Int       // fee payer signature
	SenderHash common.Hash    // EIP-1559 hash of the sender's inner transaction
	// Invalid is set when the fee payer signature does not recover to the
	// declared fee payer, or no fee payer is declared. go-stablenet v1.0.0
	// checked the signature only in the transaction pool, so blocks of that
	// era can hold such transactions; consensus then charged the declared
	// fee payer, or the sender when none was declared (FeePayer says which).
	// It is only set under the AcceptAndMark policy.
	Invalid bool
}

// invalidFeePayers counts decoded transactions with an invalid fee payer.
var invalidFeePayers atomic.Uint64

// InvalidFeePayerSignatures returns how many fee delegation transactions
// with an invalid fee payer signature were decoded by this process.
func InvalidFeePayerSignatures() uint64 { return invalidFeePayers.Load() }

var feeDelegationKey = model.NewExtKey(ExtensionName)

// feeDelegationRecord is the stored form of FeeDelegation. Fields may only be
// appended.
type feeDelegationRecord struct {
	FeePayer   common.Address
	V, R, S    *big.Int
	SenderHash common.Hash
	Invalid    bool `rlp:"optional"`
}

func init() {
	model.RegisterExtCodec(feeDelegationKey, model.ExtCodec{
		Encode: func(v any) ([]byte, error) {
			fd, ok := v.(*FeeDelegation)
			if !ok {
				return nil, fmt.Errorf("feedelegation: extension holds %T", v)
			}
			return rlp.EncodeToBytes(&feeDelegationRecord{fd.FeePayer, fd.V, fd.R, fd.S, fd.SenderHash, fd.Invalid})
		},
		Decode: func(data []byte) (any, error) {
			var r feeDelegationRecord
			if err := rlp.DecodeBytes(data, &r); err != nil {
				return nil, err
			}
			return &FeeDelegation{FeePayer: r.FeePayer, V: r.V, R: r.R, S: r.S, SenderHash: r.SenderHash, Invalid: r.Invalid}, nil
		},
		JSON: &model.ExtJSON{Names: []string{"feePayer", "fv", "fr", "fs"}, Encode: feeDelegationJSONForm,
			Members: []model.ExtJSONMember{
				{Name: "feePayer", Object: model.ExtJSONTransaction, Type: model.ExtJSONAddress},
				{Name: "fv", Object: model.ExtJSONTransaction, Type: model.ExtJSONQuantity},
				{Name: "fr", Object: model.ExtJSONTransaction, Type: model.ExtJSONQuantity},
				{Name: "fs", Object: model.ExtJSONTransaction, Type: model.ExtJSONQuantity},
			}},
	})
}

// feeDelegationNested is what the node does not answer, written under
// extensions.
type feeDelegationNested struct {
	// SenderTransactionHash is the hash of the sender's inner EIP-1559
	// transaction, signature included. It is not the hash the sender signed.
	SenderTransactionHash common.Hash `json:"senderTransactionHash"`
	FeePayerInvalid       bool        `json:"feePayerInvalid"`
}

// feeDelegationJSONForm writes feePayer, fv, fr and fs under the node's
// names. feePayer is the account that paid: the declared fee payer, or the
// sender when none was declared. fv, fr and fs are left out when the
// transaction carries no fee payer signature.
func feeDelegationJSONForm(v any) (model.ExtJSONValue, error) {
	var out model.ExtJSONValue
	fd, ok := v.(*FeeDelegation)
	if !ok {
		return out, fmt.Errorf("feedelegation: extension holds %T", v)
	}
	if fd == nil {
		return out, nil
	}
	out.Top = append(out.Top, model.ExtJSONField{Name: "feePayer", Value: fd.FeePayer})
	zero := func(v *big.Int) bool { return v == nil || v.Sign() == 0 }
	if !zero(fd.V) || !zero(fd.R) || !zero(fd.S) {
		// A nil value of a signature is null, which is left out.
		out.Top = append(out.Top,
			model.ExtJSONField{Name: "fv", Value: (*hexutil.Big)(fd.V)},
			model.ExtJSONField{Name: "fr", Value: (*hexutil.Big)(fd.R)},
			model.ExtJSONField{Name: "fs", Value: (*hexutil.Big)(fd.S)})
	}
	out.Nested = feeDelegationNested{SenderTransactionHash: fd.SenderHash, FeePayerInvalid: fd.Invalid}
	return out, nil
}

// Of returns the fee delegation data of tx, if it has any.
func Of(tx *model.Transaction) (*FeeDelegation, bool) {
	fd, ok := tx.Ext.Get(feeDelegationKey).(*FeeDelegation)
	return fd, ok
}

// PayerOf returns the account that pays gas for tx: the fee payer of a fee
// delegation transaction, otherwise the sender.
func PayerOf(tx *model.Transaction) common.Address {
	if fd, ok := Of(tx); ok {
		return fd.FeePayer
	}
	return tx.From
}
