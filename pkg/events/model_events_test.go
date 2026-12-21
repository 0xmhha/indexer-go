package events

import (
	"encoding/json"
	"math/big"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// chainSpecificBlock is a block whose hashes the go-ethereum rules do not
// reproduce: its hash is not the header's Ethereum hash, and its
// transaction has a type go-ethereum cannot decode (as a StableNet fee
// delegation transaction, 0x16).
func chainSpecificBlock() (*model.Block, *model.Receipt) {
	to := common.HexToAddress("0xabcde")
	tx := &model.Transaction{
		Hash: common.HexToHash("0xfd"), Type: 0x16, ChainID: big.NewInt(8283), Nonce: 3,
		GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(2), Gas: 21000, To: &to, Value: big.NewInt(1005),
		From: common.HexToAddress("0xa3"), Signature: model.Signature{V: big.NewInt(1), R: big.NewInt(2), S: big.NewInt(3)},
	}
	b := &model.Block{
		Hash: common.HexToHash("0xb1"), Number: 33, ParentHash: common.HexToHash("0xb0"),
		Miner: common.HexToAddress("0xc0"), Time: 77, Transactions: []*model.Transaction{tx},
	}
	r := &model.Receipt{
		Type: 0x16, Status: 1, TxHash: tx.Hash, BlockHash: b.Hash, BlockNumber: 33, GasUsed: 21000,
		Logs: []*model.Log{{Address: to, Topics: []common.Hash{common.HexToHash("0x01")}, Data: []byte{1},
			BlockNumber: 33, BlockHash: b.Hash, TxHash: tx.Hash, Index: 4}},
	}
	return b, r
}

// TestModelEventsCarryModelHashes: events built from the model carry the
// chain's hashes, even where the go-ethereum views of the same block and
// transaction hash differently.
func TestModelEventsCarryModelHashes(t *testing.T) {
	b, r := chainSpecificBlock()
	tx := b.Transactions[0]

	be := NewBlockEvent(b)
	require.Equal(t, b.Hash, be.Hash)
	require.Equal(t, b.Number, be.Number)
	require.Equal(t, 1, be.TxCount)
	require.NotEqual(t, b.Hash, be.Block.Hash(), "the header view hashes with the Ethereum rule")
	require.Equal(t, b.ParentHash, be.Block.ParentHash())
	require.Equal(t, b.Miner, be.Block.Coinbase())
	require.Empty(t, be.Block.Transactions(), "the event holds the header only")

	te := NewBlockTransactionEvent(tx, r, b.Number, b.Hash, 0)
	require.Equal(t, tx.Hash, te.Hash)
	require.Equal(t, tx.From, te.From)
	require.Equal(t, *tx.To, *te.To)
	require.NotSame(t, tx.To, te.To, "the recipient is copied")
	require.Equal(t, "1005", te.Value)
	require.Equal(t, b.Hash, te.BlockHash)
	require.Nil(t, te.Tx, "a block's transaction is kept as the model")
	view := te.Transaction()
	require.NotNil(t, view)
	require.NotEqual(t, tx.Hash, view.Hash(), "the go-ethereum view of 0x16 is another transaction")

	le := NewBlockLogEvent(r.Logs[0])
	require.Equal(t, gethconv.LogToGeth(r.Logs[0]), le.Log)
}

// TestBlockTransactionEventJSON: the JSON of an indexed block's transaction
// event (notification payloads) holds the go-ethereum views of its
// transaction and receipt, while the outbox encoding leaves both out.
func TestBlockTransactionEventJSON(t *testing.T) {
	b, r := chainSpecificBlock()
	tx := b.Transactions[0]
	te := NewBlockTransactionEvent(tx, r, b.Number, b.Hash, 0)

	view, err := gethconv.TxToGeth(tx)
	require.NoError(t, err)
	legacy := *te
	legacy.Tx, legacy.Receipt, legacy.tx, legacy.receipt = view, gethconv.ReceiptToGeth(r), nil, nil
	want, err := json.Marshal(&legacy)
	require.NoError(t, err)
	got, err := json.Marshal(te)
	require.NoError(t, err)
	require.JSONEq(t, string(want), string(got))
	require.Equal(t, string(want), string(got), "the same bytes as an event holding the views")

	encoded, err := MarshalEvent(te)
	require.NoError(t, err)
	decoded, err := UnmarshalEvent(EventTypeTransaction, encoded)
	require.NoError(t, err)
	d := decoded.(*TransactionEvent)
	require.Nil(t, d.Transaction(), "the outbox keeps neither the transaction nor its view")
	require.Equal(t, tx.Hash, d.Hash)

	pending := NewTransactionEvent(view, 0, common.Hash{}, 0, tx.From, nil)
	require.Same(t, view, pending.Transaction(), "a pending transaction is its own view")
}

// TestBlockTransactionEventWithoutValue: a transaction without a value
// reports 0, as its go-ethereum view does.
func TestBlockTransactionEventWithoutValue(t *testing.T) {
	tx := &model.Transaction{Hash: common.HexToHash("0x1"), GasPrice: big.NewInt(1), Gas: 21000,
		Signature: model.Signature{V: big.NewInt(27), R: big.NewInt(1), S: big.NewInt(1)}}
	te := NewBlockTransactionEvent(tx, nil, 1, common.HexToHash("0xb"), 0)
	require.Equal(t, "0", te.Value)
	require.Nil(t, te.To)
	view := te.Transaction()
	require.NotNil(t, view)
	require.Equal(t, view.Value().String(), te.Value)

	data, err := json.Marshal(te)
	require.NoError(t, err)
	require.Contains(t, string(data), `"Receipt":null`)
}

// TestBlockTransactionEventSharedReaders: the bus hands one event to every
// subscriber, so Transaction and MarshalJSON must only read it. Run with
// -race: a view cached in the event would be a data race.
func TestBlockTransactionEventSharedReaders(t *testing.T) {
	const readers = 8
	b, r := chainSpecificBlock()
	te := NewBlockTransactionEvent(b.Transactions[0], r, b.Number, b.Hash, 0)
	want, err := json.Marshal(te)
	require.NoError(t, err)

	var wg sync.WaitGroup
	results := make([][]byte, readers)
	for i := range readers {
		wg.Go(func() {
			if te.Transaction() == nil {
				return
			}
			results[i], _ = json.Marshal(te)
		})
	}
	wg.Wait()
	for i, got := range results {
		require.Equal(t, string(want), string(got), "reader %d", i)
	}
	require.Nil(t, te.Tx, "readers leave the event as built")
}
