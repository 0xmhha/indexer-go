package feedelegation_test

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains/capabilities/feedelegation"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// encodeTx builds the canonical encoding of a fee delegation transaction
// whose fee payer signature is made by payerSigner for declaredPayer.
func encodeTx(t *testing.T, senderKey, payerSigner string, declaredPayer common.Address) []byte {
	t.Helper()
	sk, err := crypto.HexToECDSA(senderKey)
	require.NoError(t, err)
	pk, err := crypto.HexToECDSA(payerSigner)
	require.NoError(t, err)
	chainID := big.NewInt(8283)
	to := common.Address{0xab}
	inner := &types.DynamicFeeTx{ChainID: chainID, Nonce: 1, GasTipCap: big.NewInt(2), GasFeeCap: big.NewInt(100), Gas: 21000, To: &to, Value: big.NewInt(1), Data: []byte{}}
	sv, sr, ss := types.MustSignNewTx(sk, types.NewLondonSigner(chainID), inner).RawSignatureValues()
	fields := []any{chainID, inner.Nonce, inner.GasTipCap, inner.GasFeeCap, inner.Gas, to, inner.Value, inner.Data, types.AccessList{}, sv, sr, ss}
	p, err := rlp.EncodeToBytes([]any{fields, declaredPayer})
	require.NoError(t, err)
	sig, err := crypto.Sign(crypto.Keccak256(append([]byte{feedelegation.TxType}, p...)), pk)
	require.NoError(t, err)
	fr, fs, fv := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:64]), big.NewInt(int64(sig[64]))
	payload, err := rlp.EncodeToBytes([]any{fields, declaredPayer, fv, fr, fs})
	require.NoError(t, err)
	return append([]byte{feedelegation.TxType}, payload...)
}

const (
	keyA = "1111111111111111111111111111111111111111111111111111111111111111"
	keyB = "2222222222222222222222222222222222222222222222222222222222222222"
	keyC = "3333333333333333333333333333333333333333333333333333333333333333"
)

func addr(t *testing.T, k string) common.Address {
	t.Helper()
	pk, err := crypto.HexToECDSA(k)
	require.NoError(t, err)
	return crypto.PubkeyToAddress(pk.PublicKey)
}

func TestInvalidFeePayerPolicy(t *testing.T) {
	valid := encodeTx(t, keyA, keyB, addr(t, keyB))
	forged := encodeTx(t, keyA, keyC, addr(t, keyB)) // signed by another key

	accept, err := feedelegation.New(
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeGasFeeCap))
	require.NoError(t, err)
	reject, err := feedelegation.New(
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.Reject),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeGasFeeCap))
	require.NoError(t, err)

	for _, c := range []struct {
		name        string
		enc         []byte
		cap         *feedelegation.Capability
		wantErr     error
		wantInvalid bool
	}{
		{"valid accept", valid, accept, nil, false},
		{"valid reject", valid, reject, nil, false},
		{"forged accept", forged, accept, nil, true},
		{"forged reject", forged, reject, feedelegation.ErrInvalidFeePayer, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tx, err := c.cap.DecodeBinary(c.enc)
			if c.wantErr != nil {
				require.ErrorIs(t, err, c.wantErr)
				return
			}
			require.NoError(t, err)
			fd, ok := feedelegation.Of(tx)
			require.True(t, ok)
			require.Equal(t, c.wantInvalid, fd.Invalid)
			require.Equal(t, addr(t, keyB), feedelegation.PayerOf(tx), "the declared payer pays")
		})
	}

	_, err = accept.DecodeBinary([]byte{0x02, 0xc0})
	require.Error(t, err, "not a fee delegation transaction")
}

func TestNoBaseFeeRule(t *testing.T) {
	tx := &model.Transaction{Type: feedelegation.TxType, GasPrice: big.NewInt(100), GasTipCap: big.NewInt(3), GasFeeCap: big.NewInt(100)}
	other := &model.Transaction{Type: 2, GasPrice: big.NewInt(7), GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(50)}
	for rule, want := range map[feedelegation.NoBaseFeeRule]int64{
		feedelegation.NoBaseFeeGasFeeCap:    100,
		feedelegation.NoBaseFeeMinTipFeeCap: 3,
	} {
		c, err := feedelegation.New(
			feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark),
			feedelegation.WithNoBaseFeeRule(rule))
		require.NoError(t, err)
		require.Equal(t, big.NewInt(want), c.NoBaseFeeGasPrice(tx))
		require.Equal(t, big.NewInt(7), c.NoBaseFeeGasPrice(other), "other types keep their gas price")
	}
}

func TestNoBaseFeeGasPriceBoundaries(t *testing.T) {
	big64 := big.NewInt
	fd := func(price, tip, feeCap *big.Int) *model.Transaction {
		return &model.Transaction{Type: feedelegation.TxType, GasPrice: price, GasTipCap: tip, GasFeeCap: feeCap}
	}
	for _, c := range []struct {
		name string
		rule feedelegation.NoBaseFeeRule
		tx   *model.Transaction
		want *big.Int
	}{
		{"min rule, tip equals fee cap", feedelegation.NoBaseFeeMinTipFeeCap, fd(big64(9), big64(9), big64(9)), big64(9)},
		{"min rule, tip above fee cap: fee cap wins", feedelegation.NoBaseFeeMinTipFeeCap, fd(big64(5), big64(8), big64(5)), big64(5)},
		{"fee cap rule, tip below fee cap: unchanged", feedelegation.NoBaseFeeGasFeeCap, fd(big64(9), big64(2), big64(9)), big64(9)},
		{"fee cap rule, tip above fee cap: unchanged", feedelegation.NoBaseFeeGasFeeCap, fd(big64(5), big64(8), big64(5)), big64(5)},
		{"min rule, nil tip: fee cap", feedelegation.NoBaseFeeMinTipFeeCap, fd(big64(9), nil, big64(9)), big64(9)},
		{"fee cap rule, nil tip: fee cap", feedelegation.NoBaseFeeGasFeeCap, fd(big64(9), nil, big64(9)), big64(9)},
		{"min rule, nil fee cap: unknown", feedelegation.NoBaseFeeMinTipFeeCap, fd(nil, big64(2), nil), nil},
		{"fee cap rule, nil fee cap: unknown", feedelegation.NoBaseFeeGasFeeCap, fd(nil, big64(2), nil), nil},
		{"other type, nil gas price: unknown", feedelegation.NoBaseFeeMinTipFeeCap, &model.Transaction{Type: 2}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			cp, err := feedelegation.New(
				feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark),
				feedelegation.WithNoBaseFeeRule(c.rule))
			require.NoError(t, err)
			var got *big.Int
			require.NotPanics(t, func() { got = cp.NoBaseFeeGasPrice(c.tx) })
			require.Equal(t, c.want, got)
		})
	}
}

func TestNoBaseFeeGasPriceReturnsACopy(t *testing.T) {
	cp, err := feedelegation.New(
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeMinTipFeeCap))
	require.NoError(t, err)
	tx := &model.Transaction{Type: feedelegation.TxType, GasTipCap: big.NewInt(3), GasFeeCap: big.NewInt(9)}
	got := cp.NoBaseFeeGasPrice(tx)
	got.SetInt64(1)
	require.Equal(t, big.NewInt(3), tx.GasTipCap)
}
