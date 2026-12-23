package jsonv2_test

import (
	"crypto/ecdsa"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

const fixtureChainID = 1337

var fixtureRecipient = common.HexToAddress("0x00000000000000000000000000000000000abcde")

// fixtureKey is derived, so the tests carry no key value.
func fixtureKey(t testing.TB) *ecdsa.PrivateKey {
	k, err := crypto.ToECDSA(crypto.Keccak256([]byte("jsonv2 test sender")))
	require.NoError(t, err)
	return k
}

type fixture struct {
	tx      *model.Transaction
	receipt *model.Receipt
	geth    *types.Transaction
}

func signed(t testing.TB, inner types.TxData) *types.Transaction {
	tx, err := types.SignNewTx(fixtureKey(t), types.LatestSignerForChainID(big.NewInt(fixtureChainID)), inner)
	require.NoError(t, err)
	return tx
}

// txFixtures returns one signed transaction of each kind, in a stable order.
func txFixtures(t testing.TB) []struct {
	name string
	tx   *types.Transaction
} {
	chain := big.NewInt(fixtureChainID)
	al := types.AccessList{{Address: fixtureRecipient, StorageKeys: []common.Hash{common.HexToHash("0x1")}}, {Address: common.HexToAddress("0x2")}}
	auth, err := types.SignSetCode(fixtureKey(t), types.SetCodeAuthorization{ChainID: *uint256.NewInt(fixtureChainID), Address: fixtureRecipient, Nonce: 9})
	require.NoError(t, err)
	unprotected, err := types.SignNewTx(fixtureKey(t), types.HomesteadSigner{}, &types.LegacyTx{Nonce: 1, GasPrice: big.NewInt(5), Gas: 21000, To: &fixtureRecipient, Value: big.NewInt(7)})
	require.NoError(t, err)
	u := func(v uint64) *uint256.Int { return uint256.NewInt(v) }
	return []struct {
		name string
		tx   *types.Transaction
	}{
		{"legacy", signed(t, &types.LegacyTx{Nonce: 0, GasPrice: big.NewInt(1_000_000_000), Gas: 21000, To: &fixtureRecipient, Value: big.NewInt(1)})},
		{"legacy-unprotected", unprotected},
		{"type1", signed(t, &types.AccessListTx{ChainID: chain, Nonce: 2, GasPrice: big.NewInt(10), Gas: 30000, To: &fixtureRecipient, Value: big.NewInt(0), AccessList: al})},
		{"type2", signed(t, &types.DynamicFeeTx{ChainID: chain, Nonce: 3, GasTipCap: big.NewInt(2), GasFeeCap: big.NewInt(100), Gas: 50000, To: &fixtureRecipient, Value: big.NewInt(3), Data: []byte{0xde, 0xad}})},
		{"creation", signed(t, &types.DynamicFeeTx{ChainID: chain, Nonce: 4, GasTipCap: big.NewInt(2), GasFeeCap: big.NewInt(100), Gas: 90000, Value: big.NewInt(0), Data: []byte{0x60, 0x00}})},
		{"type3", signed(t, &types.BlobTx{ChainID: u(fixtureChainID), Nonce: 5, GasTipCap: u(2), GasFeeCap: u(100), Gas: 21000, To: fixtureRecipient, Value: u(0), BlobFeeCap: u(9), BlobHashes: []common.Hash{common.HexToHash("0x01aa")}})},
		{"type4", signed(t, &types.SetCodeTx{ChainID: u(fixtureChainID), Nonce: 6, GasTipCap: u(2), GasFeeCap: u(100), Gas: 60000, To: fixtureRecipient, Value: u(0), AuthList: []types.SetCodeAuthorization{auth}})},
	}
}

// fixtures turns txFixtures into the model, with receipts, at block 7.
func fixtures(t testing.TB) map[string]fixture {
	out := map[string]fixture{}
	blockHash := common.HexToHash("0xb10c")
	for i, f := range txFixtures(t) {
		m, err := gethconv.RecoverTx(f.tx)
		require.NoError(t, err)
		m.BlockHash, m.BlockNumber, m.Index = blockHash, 7, uint(i)
		r := &model.Receipt{
			Type: m.Type, Status: model.ReceiptStatusSuccessful, CumulativeGasUsed: 21000 * uint64(i+1), GasUsed: 21000,
			EffectiveGasPrice: big.NewInt(12), Bloom: make([]byte, types.BloomByteLength), Logs: []*model.Log{},
			TxHash: m.Hash, TxIndex: uint(i), BlockHash: blockHash, BlockNumber: 7,
		}
		// Without fee caps the price paid is the signed gas price.
		if m.Type <= types.AccessListTxType {
			r.EffectiveGasPrice = m.GasPrice
		}
		switch f.name {
		case "creation":
			addr := crypto.CreateAddress(m.From, m.Nonce)
			r.ContractAddress = &addr
		case "type3":
			r.BlobGasUsed, r.BlobGasPrice = 131072, big.NewInt(1)
		case "type2":
			r.Logs = []*model.Log{{
				Address: fixtureRecipient, Topics: []common.Hash{common.HexToHash("0x7")}, Data: []byte{1},
				BlockNumber: 7, BlockHash: blockHash, TxHash: m.Hash, TxIndex: uint(i), Index: 0,
			}}
			r.Bloom = types.CreateBloom(&types.Receipt{Logs: gethconv.LogsToGeth(r.Logs)}).Bytes()
		}
		out[f.name] = fixture{tx: m, receipt: r, geth: f.tx}
	}
	return out
}

// headerBlock builds a block without transactions from a go-ethereum header.
func headerBlock(t testing.TB, h *types.Header, body types.Body) *model.Block {
	b := types.NewBlockWithHeader(h).WithBody(body)
	m, err := gethconv.BlockFromGeth(b)
	require.NoError(t, err)
	return m
}

func preLondonHeader() *types.Header {
	return &types.Header{
		ParentHash: common.HexToHash("0xaa"), UncleHash: types.EmptyUncleHash, Coinbase: fixtureRecipient,
		Root: common.HexToHash("0x1"), TxHash: types.EmptyTxsHash, ReceiptHash: types.EmptyReceiptsHash,
		Difficulty: big.NewInt(131072), Number: big.NewInt(100), GasLimit: 8_000_000, Time: 1_600_000_000,
		Extra: []byte("x"), Nonce: types.EncodeNonce(42),
	}
}

func postPragueHeader() *types.Header {
	h := preLondonHeader()
	h.Difficulty, h.Nonce, h.BaseFee = big.NewInt(0), types.BlockNonce{}, big.NewInt(1_000_000_000)
	var used, excess uint64 = 131072, 0
	root, beacon, requests := types.EmptyWithdrawalsHash, common.HexToHash("0xbe"), types.EmptyRequestsHash
	h.WithdrawalsHash, h.BlobGasUsed, h.ExcessBlobGas, h.ParentBeaconRoot, h.RequestsHash = &root, &used, &excess, &beacon, &requests
	return h
}

func gethReceipt(r *model.Receipt) *types.Receipt { return gethconv.ReceiptToGeth(r) }

func bodyOf() types.Body { return types.Body{} }
