package aa

import (
	"context"
	"encoding/json"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/userop"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// recordingSetCode keeps what the SetCode processor writes.
type recordingSetCode struct {
	port.SetCodeIndexWriter
	records []*port.SetCodeAuthorizationRecord
}

func (r *recordingSetCode) IncrementSetCodeStats(context.Context, common.Address, bool, bool, uint64) error {
	return nil
}

func (r *recordingSetCode) SaveSetCodeAuthorizations(_ context.Context, rs []*port.SetCodeAuthorizationRecord) error {
	r.records = append(r.records, rs...)
	return nil
}

func (r *recordingSetCode) UpdateAddressDelegationState(context.Context, *port.AddressDelegationState) error {
	return nil
}

func setCodeTx(auths ...model.SetCodeAuthorization) *model.Transaction {
	return &model.Transaction{Type: setCodeTxType, Hash: common.HexToHash("0x7702"), AuthList: auths}
}

func TestSetCodeTxTypeMatchesGeth(t *testing.T) {
	assert.EqualValues(t, types.SetCodeTxType, setCodeTxType)
}

// A chain id of nil (any chain) is stored as 0, not null, and the record
// holds copies of the model's big integers.
func TestSetCodeRecordCopiesBigInts(t *testing.T) {
	r, s := big.NewInt(11), big.NewInt(12)
	auth := model.SetCodeAuthorization{Address: common.HexToAddress("0xbeef"), R: r, S: s}
	store := &recordingSetCode{}
	err := NewSetCodeProcessor(zap.NewNop(), store).ProcessSetCodeTransactionAt(
		context.Background(), setCodeTx(auth), &model.Receipt{Status: model.ReceiptStatusSuccessful}, 5, common.Hash{1}, 1000, 0)
	require.NoError(t, err)
	require.Len(t, store.records, 1)
	rec := store.records[0]

	require.NotNil(t, rec.ChainID)
	assert.Equal(t, 0, rec.ChainID.Sign())
	js, err := json.Marshal(rec)
	require.NoError(t, err)
	assert.Contains(t, string(js), `"chainId":0`)

	r.SetInt64(99)
	s.SetInt64(99)
	assert.Equal(t, int64(11), rec.R.Int64(), "the record does not alias the model's R")
	assert.Equal(t, int64(12), rec.S.Int64(), "the record does not alias the model's S")
}

func TestSetCodeIgnoresOtherTypesAndEmptyAuthList(t *testing.T) {
	store := &recordingSetCode{}
	p := NewSetCodeProcessor(zap.NewNop(), store)
	ctx := context.Background()
	other := legacyTx()
	other.AuthList = []model.SetCodeAuthorization{{ChainID: big.NewInt(1), Address: common.HexToAddress("0xbeef")}}
	require.NoError(t, p.ProcessSetCodeTransactionAt(ctx, other, nil, 1, common.Hash{}, 0, 0))
	require.NoError(t, p.ProcessSetCodeTransactionAt(ctx, setCodeTx(), nil, 1, common.Hash{}, 0, 0))
	assert.Empty(t, store.records)
}

// recordingUserOps keeps the UserOperations the processor saves.
type recordingUserOps struct {
	failingUserOps
	ops []*userop.UserOperation
}

func (r *recordingUserOps) SaveUserOps(_ context.Context, ops []*userop.UserOperation) error {
	r.ops = append(r.ops, ops...)
	return nil
}

func TestProcessUserOpsRecordsBlockHashAndSender(t *testing.T) {
	entryPoint := common.HexToAddress("0x0000000071727De22E5E9d8BAf0edAc6f37da032")
	bundler := common.HexToAddress("0xb0b0")
	userOpHash := common.HexToHash("0xaa")
	account := common.HexToAddress("0x5e")
	data := make([]byte, 128)
	data[31] = 7  // nonce
	data[63] = 1  // success
	data[95] = 10 // actual gas cost
	data[127] = 5 // actual gas used

	txHash := common.HexToHash("0xfeed")
	receipt := &model.Receipt{TxHash: txHash, Status: model.ReceiptStatusSuccessful, Logs: []*model.Log{{
		Address: entryPoint, Index: 3, Data: data,
		Topics: []common.Hash{userop.UserOperationEventSig, userOpHash, common.BytesToHash(account.Bytes()), {}},
	}}}
	blockHash := common.HexToHash("0xb10c")
	bundles := []UserOpBundle{
		{Sender: common.HexToAddress("0x01"), Receipt: &model.Receipt{TxHash: common.HexToHash("0x1")}}, // no EntryPoint event
		{Sender: bundler, Receipt: receipt},
	}

	store := &recordingUserOps{failingUserOps: failingUserOps{accountErr: port.ErrNotFound}}
	require.NoError(t, NewUserOpProcessor(zap.NewNop(), store).ProcessUserOps(context.Background(), 12, blockHash, 1000, bundles))
	require.Len(t, store.ops, 1)
	op := store.ops[0]
	assert.Equal(t, uint64(12), op.BlockNumber)
	assert.Equal(t, blockHash, op.BlockHash, "the hash is the one the caller gives")
	assert.Equal(t, bundler, op.Bundler, "the bundler is the bundle's sender")
	assert.Equal(t, txHash, op.TransactionHash)
	assert.Equal(t, uint32(3), op.UserLogsStartIndex)
}
