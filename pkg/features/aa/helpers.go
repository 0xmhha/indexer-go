package aa

import (
	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// buildReceiptMap creates a map for O(1) receipt lookup by transaction hash
// This avoids O(n²) complexity when matching transactions to receipts
func buildReceiptMap(receipts []*model.Receipt) map[common.Hash]*model.Receipt {
	receiptMap := make(map[common.Hash]*model.Receipt, len(receipts))
	for _, receipt := range receipts {
		if receipt != nil {
			receiptMap[receipt.TxHash] = receipt
		}
	}
	return receiptMap
}

// getTransactionSender returns the transaction's model From, the sender the
// chain profile recovered. Profiles fail decoding when recovery fails, so From
// is set for every decoded block; it is the zero address only when From was
// left unset. A nil transaction is not supported.
func getTransactionSender(tx *model.Transaction) common.Address {
	return tx.From
}
