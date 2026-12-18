package token

import (
	"context"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/core/gethconv"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var update = flag.Bool("update", false, "rewrite testdata golden files")

func word(n uint64) []byte {
	return common.LeftPadBytes(new(big.Int).SetUint64(n).Bytes(), 32)
}

func addrTopic(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }

// scenarioNative is the excluded native coin contract of the scenario.
var scenarioNative = common.HexToAddress("0x00000000000000000000000000000000000000f0")

// scenarioLogs returns the receipts of a block holding ERC-20 and ERC-721
// transfers, a removed transfer, an ERC-1155 TransferSingle (not handled) and
// logs that must be filtered out.
func scenarioLogs() [][]*model.Log {
	token20 := common.HexToAddress("0x1111000000000000000000000000000000000001")
	token721 := common.HexToAddress("0x2222000000000000000000000000000000000002")
	a := common.HexToAddress("0xaaaa000000000000000000000000000000000001")
	b := common.HexToAddress("0xbbbb000000000000000000000000000000000002")
	transfer := common.HexToHash(port.ERC20TransferTopic)
	single := common.HexToHash("0xc3d58168c5ae7397731d063d5bbf3d657854427343f4c083240f7aacaa2d0f62")
	tx1, tx2, tx3 := common.HexToHash("0x01"), common.HexToHash("0x02"), common.HexToHash("0x03")
	blockHash := common.HexToHash("0xb10c")
	log := func(tx common.Hash, txIndex, index uint, addr common.Address, topics []common.Hash, data []byte) *model.Log {
		return &model.Log{Address: addr, Topics: topics, Data: data, BlockNumber: 7,
			BlockHash: blockHash, TxHash: tx, TxIndex: txIndex, Index: index}
	}
	removed := log(tx3, 2, 9, token20, []common.Hash{transfer, addrTopic(a), addrTopic(b)}, word(77))
	removed.Removed = true
	return [][]*model.Log{
		{
			log(tx1, 0, 0, token20, []common.Hash{transfer, addrTopic(a), addrTopic(b)}, word(1000)),
			log(tx1, 0, 1, token721, []common.Hash{transfer, addrTopic(a), addrTopic(b), common.BigToHash(big.NewInt(42))}, nil),
			log(tx1, 0, 2, scenarioNative, []common.Hash{transfer, addrTopic(a), addrTopic(b)}, word(5)), // native coin
		},
		{},
		{
			log(tx2, 1, 3, token20, []common.Hash{transfer, addrTopic(b), addrTopic(a)}, word(1)),
			log(tx2, 1, 4, token20, []common.Hash{transfer, addrTopic(a), addrTopic(b)}, nil),                                                                      // short data
			log(tx2, 1, 5, token20, []common.Hash{transfer, addrTopic(a)}, word(3)),                                                                                // two topics
			log(tx2, 1, 6, token20, []common.Hash{transfer}, word(3)),                                                                                              // one topic
			log(tx2, 1, 7, token20, nil, nil),                                                                                                                      // no topics
			log(tx2, 1, 8, token20, []common.Hash{single, addrTopic(a), addrTopic(a), addrTopic(b)}, word(1)),                                                      // ERC-1155 TransferSingle
			log(tx2, 1, 10, token721, []common.Hash{transfer, addrTopic(b), addrTopic(a), common.BigToHash(big.NewInt(43)), common.BigToHash(big.NewInt(1))}, nil), // five topics
		},
		{removed},
	}
}

// blockOf builds the block a handler sees from per-receipt logs.
func blockOf(perReceipt [][]*model.Log) *feature.Block {
	mb := &model.Block{Number: 7, Hash: common.HexToHash("0xb10c"), Time: 1700000000}
	b := &feature.Block{Model: mb}
	for i, logs := range perReceipt {
		txHash := common.HexToHash(fmt.Sprintf("0x%02x", i+1))
		b.Receipts = append(b.Receipts, &model.Receipt{TxHash: txHash, TxIndex: uint(i), Logs: logs})
	}
	return b
}

// runScenario indexes the scenario block and returns every stored key and
// value. The handler publishes no events.
func runScenario(t *testing.T, mutate func(*feature.Block)) string {
	t.Helper()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	native := scenarioNative
	h := &transfers{w: db, excluded: &native}
	b := blockOf(scenarioLogs())
	if mutate != nil {
		mutate(b)
	}
	if err := h.HandleBlock(context.Background(), b); err != nil {
		t.Fatalf("HandleBlock: %v", err)
	}
	var sb strings.Builder
	sb.WriteString("# stored\n")
	err = db.Scan(context.Background(), nil, nil, false, func(k, v []byte) bool {
		fmt.Fprintf(&sb, "%x = %x\n", k, v)
		return true
	})
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	return sb.String()
}

// withGethView fills the go-ethereum receipts the way the fetch pipeline does.
func withGethView(b *feature.Block) {
	b.GethReceipts = gethconv.ReceiptsToGeth(b.Receipts)
}

// TestHandleBlockGolden pins the stored keys and values of one
// representative block.
func TestHandleBlockGolden(t *testing.T) {
	got := runScenario(t, withGethView)
	path := filepath.Join("testdata", "handle_block.golden")
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	if got != string(want) {
		t.Errorf("handler output differs from %s\n--- got ---\n%s", path, got)
	}
}
