package aa

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// legacyTx is a non-SetCode transaction.
func legacyTx() *model.Transaction {
	return &model.Transaction{
		Type:     types.LegacyTxType,
		Gas:      21000,
		GasPrice: big.NewInt(1000000000),
		To:       &common.Address{},
		Value:    big.NewInt(0),
	}
}

func TestNewSetCodeProcessor(t *testing.T) {
	p := NewSetCodeProcessor(zap.NewNop(), nil)
	if p == nil {
		t.Fatal("expected non-nil processor")
	}
}

func TestIsSetCodeTransaction_Legacy(t *testing.T) {
	tx := legacyTx()

	if IsSetCodeTransaction(tx) {
		t.Error("expected legacy tx not to be SetCode")
	}
}

func TestIsSetCodeTransaction_DynamicFee(t *testing.T) {
	tx := &model.Transaction{Type: types.DynamicFeeTxType, Gas: 21000, To: &common.Address{}, Value: big.NewInt(0)}

	if IsSetCodeTransaction(tx) {
		t.Error("expected dynamic fee tx not to be SetCode")
	}
}

func TestIsSetCodeTransaction_SetCode(t *testing.T) {
	if !IsSetCodeTransaction(setCodeTx()) {
		t.Error("expected type 4 tx to be SetCode")
	}
}
