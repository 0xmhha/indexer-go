package postgres

import (
	"math/big"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// methodSelectorLength is the length of the method selector at the start of
// a call's input.
const methodSelectorLength = 4

// transactionFilterColumns returns the values of the tx_type, value and
// method_selector columns of tx. A missing value counts as zero and the
// selector is nil (NULL) for an input shorter than one, contract creations
// included otherwise, as port.TransactionFilter matches them.
func transactionFilterColumns(tx *model.Transaction) (kind int32, value pgtype.Numeric, selector []byte) {
	v := tx.Value
	if v == nil {
		v = new(big.Int)
	}
	if len(tx.Input) >= methodSelectorLength {
		selector = tx.Input[:methodSelectorLength]
	}
	return int32(tx.Type), pgtype.Numeric{Int: v, Valid: true}, selector
}

// receiptGasUsed returns the value of the gas_used column of r. The column
// is numeric because gas is a uint64, which bigint does not hold.
func receiptGasUsed(r *model.Receipt) pgtype.Numeric {
	return pgtype.Numeric{Int: new(big.Int).SetUint64(r.GasUsed), Valid: true}
}
