package feedelegation

import (
	"encoding/json"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/model/jsonv2"
)

func TestFeeDelegationJSON(t *testing.T) {
	payer := common.HexToAddress("0x1234")
	senderHash := common.HexToHash("0x99")
	zero := new(big.Int)
	tests := map[string]struct {
		fd        FeeDelegation
		signature bool
	}{
		"signed":                 {FeeDelegation{FeePayer: payer, V: zero, R: big.NewInt(2), S: big.NewInt(3), SenderHash: senderHash}, true},
		"signed and invalid":     {FeeDelegation{FeePayer: payer, V: big.NewInt(1), R: big.NewInt(2), S: big.NewInt(3), SenderHash: senderHash, Invalid: true}, true},
		"no fee payer signature": {FeeDelegation{FeePayer: payer, V: zero, R: zero, S: zero, SenderHash: senderHash, Invalid: true}, false},
		"nil signature values":   {FeeDelegation{FeePayer: payer, SenderHash: senderHash, Invalid: true}, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			tx := &model.Transaction{Type: TxType}
			tx.Ext.Set(feeDelegationKey, &tc.fd)
			raw, err := jsonv2.Transaction(tx, nil, nil)
			require.NoError(t, err)
			var out struct {
				FeePayer   common.Address `json:"feePayer"`
				FV         *string        `json:"fv"`
				FR         *string        `json:"fr"`
				FS         *string        `json:"fs"`
				Extensions map[string]struct {
					SenderTransactionHash common.Hash `json:"senderTransactionHash"`
					FeePayerInvalid       bool        `json:"feePayerInvalid"`
				} `json:"extensions"`
			}
			require.NoError(t, json.Unmarshal(raw, &out))
			assert.Equal(t, payer, out.FeePayer)
			for _, v := range []*string{out.FV, out.FR, out.FS} {
				assert.Equal(t, tc.signature, v != nil, string(raw))
			}
			nested := out.Extensions[ExtensionName]
			assert.Equal(t, senderHash, nested.SenderTransactionHash)
			assert.Equal(t, tc.fd.Invalid, nested.FeePayerInvalid)
		})
	}
}
