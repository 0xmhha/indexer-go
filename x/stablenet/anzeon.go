package stablenet

import (
	"math/big"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/chains/capabilities/wbft"
	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// Anzeon fee rule (go-stablenet core/types Receipts.DeriveFields): the tip a
// transaction pays is the gas tip agreed by governance and carried in the
// WBFT extra data, except for transactions executed by an authorized
// account, which pay their own tip. Such transactions end with an
// AuthorizedTxExecuted event of the AccountManager system contract.
//
// In a block without a base fee (a chain that has not activated London;
// mainnet 8282 and testnet 8283 activate it at genesis) every transaction
// pays its gas price, which for a fee delegation transaction is the fee cap
// (go-stablenet 4d17eea018c8 core/types/receipt.go:406-409).

var (
	// AccountManagerAddress is the AccountManager system contract.
	AccountManagerAddress = common.HexToAddress("0x0000000000000000000000000000000000B00003")
	// AuthorizedTxExecutedTopic is the AuthorizedTxExecuted event signature.
	AuthorizedTxExecutedTopic = common.HexToHash("0x40e728a89c7f5b192cf1c1b747fb64d51d81c7a2b3ed4607b94d3a1e6a3e0373")
)

// HeaderGasTip returns the gas tip in a WBFT header's extra data, or nil if
// the extra data is not a WBFT extra or its tip is malformed. An empty value
// is a zero tip: go-stablenet (core/types Header.GasTip) decodes it so, and
// an unauthorized account then pays the base fee alone.
func HeaderGasTip(extra []byte) *big.Int {
	return wbft.GasTip(extra, extraLayout)
}

// EffectiveGasPrice derives a receipt's effective gas price with the Anzeon
// rule. Without a header gas tip it is the London rule.
func EffectiveGasPrice(b *model.Block, tx *model.Transaction, r *model.Receipt) *big.Int {
	if b.BaseFee == nil {
		return feeDelegationCapability.NoBaseFeeGasPrice(tx)
	}
	tip := tx.GasTipCap
	if headerTip := HeaderGasTip(b.Extra); headerTip != nil && !authorizedTx(r) {
		tip = headerTip
	}
	return evm.MinBig(new(big.Int).Add(tip, b.BaseFee), tx.GasFeeCap)
}

// authorizedTx reports whether the receipt's last log is AuthorizedTxExecuted.
func authorizedTx(r *model.Receipt) bool {
	if len(r.Logs) == 0 {
		return false
	}
	last := r.Logs[len(r.Logs)-1]
	return last.Address == AccountManagerAddress && len(last.Topics) > 0 && last.Topics[0] == AuthorizedTxExecutedTopic
}
