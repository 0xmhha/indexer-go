package systemcontracts

import (
	"context"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/events"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/storage"
	sc "github.com/0xmhha/indexer-go/x/stablenet/systemcontracts"
)

var update = flag.Bool("update", false, "rewrite testdata golden files")

func word(n uint64) []byte {
	return common.LeftPadBytes(new(big.Int).SetUint64(n).Bytes(), 32)
}

func addrTopic(a common.Address) common.Hash { return common.BytesToHash(a.Bytes()) }

// scenarioLogs returns the receipts of a block that holds decodable system
// contract events, a log of another contract, a log without topics, an
// undecodable system contract log and a removed log.
func scenarioLogs() [][]*model.Log {
	minter := common.HexToAddress("0xaaaa000000000000000000000000000000000001")
	to := common.HexToAddress("0xbbbb000000000000000000000000000000000002")
	validator := common.HexToAddress("0xcccc000000000000000000000000000000000003")
	tx1 := common.HexToHash("0x01")
	tx2 := common.HexToHash("0x02")
	tx3 := common.HexToHash("0x03")
	blockHash := common.HexToHash("0xb10c")
	log := func(tx common.Hash, txIndex, index uint, addr common.Address, topics []common.Hash, data []byte) *model.Log {
		return &model.Log{Address: addr, Topics: topics, Data: data, BlockNumber: 7,
			BlockHash: blockHash, TxHash: tx, TxIndex: txIndex, Index: index}
	}
	removed := log(tx3, 2, 5, sc.NativeCoinAdapterAddress,
		[]common.Hash{sc.EventSigBurn, addrTopic(minter)}, word(9))
	removed.Removed = true
	return [][]*model.Log{
		{
			log(tx1, 0, 0, sc.NativeCoinAdapterAddress,
				[]common.Hash{sc.EventSigMint, addrTopic(minter), addrTopic(to)}, word(1000)),
			log(tx1, 0, 1, common.HexToAddress("0xdead"), []common.Hash{sc.EventSigMint}, nil),
			log(tx1, 0, 2, sc.NativeCoinAdapterAddress, nil, nil),
		},
		{},
		{
			log(tx2, 1, 3, sc.GovValidatorAddress,
				[]common.Hash{sc.EventSigMemberAdded, addrTopic(validator)}, append(word(4), word(3)...)),
			log(tx2, 1, 4, sc.NativeCoinAdapterAddress,
				[]common.Hash{sc.EventSigMint, addrTopic(minter)}, word(1)), // undecodable
			log(tx2, 1, 6, sc.GovValidatorAddress,
				[]common.Hash{sc.EventSigMemberRemoved, addrTopic(validator)}, append(word(3), word(2)...)),
			log(tx2, 1, 7, sc.GovValidatorAddress,
				[]common.Hash{sc.EventSigMemberAdded}, nil), // too few topics
		},
		{removed},
	}
}

// blockOf builds the block a handler sees, with model receipts only.
func blockOf(perReceipt [][]*model.Log) *feature.Block {
	mb := &model.Block{Number: 7, Hash: common.HexToHash("0xb10c")}
	b := &feature.Block{Model: mb}
	for i, logs := range perReceipt {
		txHash := common.HexToHash(fmt.Sprintf("0x%02x", i+1))
		b.Receipts = append(b.Receipts, &model.Receipt{TxHash: txHash, TxIndex: uint(i), Logs: logs})
	}
	return b
}

func describeEvent(ev events.Event) string {
	switch e := ev.(type) {
	case *sc.SystemContractEvent:
		keys := make([]string, 0, len(e.Data))
		for k := range e.Data {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var sb strings.Builder
		for _, k := range keys {
			fmt.Fprintf(&sb, " %s=%v", k, e.Data[k])
		}
		return fmt.Sprintf("system %s %s block=%d tx=%s log=%d%s", e.Contract.Hex(), e.EventName,
			e.BlockNumber, e.TxHash.Hex(), e.LogIndex, sb.String())
	case *events.ValidatorSetEvent:
		return fmt.Sprintf("validator %s %s block=%d hash=%s", e.ChangeType, e.Validator.Hex(),
			e.BlockNumber, e.BlockHash.Hex())
	default:
		return fmt.Sprintf("unexpected %T", ev)
	}
}

// runScenario indexes the scenario block and returns every stored key and
// value followed by the published events.
func runScenario(t *testing.T, mutate func(*feature.Block)) string {
	t.Helper()
	db, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := sc.Open(db, zap.NewNop())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	var published []string
	publish := func(ev events.Event) bool {
		published = append(published, describeEvent(ev))
		return true
	}
	parser := sc.NewSystemContractEventParser(store, zap.NewNop())
	parser.SetPublisher(publish)
	h := &handler{parser: parser, logger: zap.NewNop(), publishFn: publish}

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
	sb.WriteString("# published\n")
	for _, p := range published {
		sb.WriteString(p + "\n")
	}
	return sb.String()
}

// TestHandleBlockGolden pins the stored keys and values and the published
// events of one representative block. The golden file was captured before
// the handler moved from the go-ethereum receipts to the model receipts.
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

// withGethView fills the go-ethereum receipts the same way the fetcher does.
func withGethView(b *feature.Block) {
	for _, r := range b.Receipts {
		gr := &types.Receipt{TxHash: r.TxHash, TransactionIndex: r.TxIndex}
		for _, l := range r.Logs {
			gr.Logs = append(gr.Logs, &types.Log{Address: l.Address, Topics: l.Topics, Data: l.Data,
				BlockNumber: l.BlockNumber, BlockHash: l.BlockHash, TxHash: l.TxHash,
				TxIndex: l.TxIndex, Index: l.Index, Removed: l.Removed})
		}
		b.GethReceipts = append(b.GethReceipts, gr)
	}
}
