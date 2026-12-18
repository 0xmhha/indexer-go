package fetch

import (
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/model"
)

// ============================================================================
// Fetcher getter/setter Tests
// ============================================================================

func newTestFetcherForHelpers(t *testing.T) *Fetcher {
	t.Helper()
	client := newMockClient()
	storage := newMockStorage()
	config := &Config{
		StartHeight: 0,
		BatchSize:   10,
		MaxRetries:  3,
		RetryDelay:  time.Second,
	}
	return NewFetcher(client, storage, config, zap.NewNop(), nil)
}

func TestFetcher_SetGetChainID(t *testing.T) {
	f := newTestFetcherForHelpers(t)

	if f.GetChainID() != "" {
		t.Error("expected empty chain ID initially")
	}

	f.SetChainID("stable-mainnet")
	if f.GetChainID() != "stable-mainnet" {
		t.Errorf("expected stable-mainnet, got %s", f.GetChainID())
	}
}

// ============================================================================
// buildReceiptMap Tests
// ============================================================================

func TestBuildReceiptMap_Empty(t *testing.T) {
	result := buildReceiptMap(nil)
	if len(result) != 0 {
		t.Error("expected empty map for nil receipts")
	}

	result = buildReceiptMap([]*model.Receipt{})
	if len(result) != 0 {
		t.Error("expected empty map for empty receipts")
	}
}

func TestBuildReceiptMap_WithReceipts(t *testing.T) {
	txHash1 := common.HexToHash("0xaaa")
	txHash2 := common.HexToHash("0xbbb")

	receipts := []*model.Receipt{
		{TxHash: txHash1, Status: 1},
		{TxHash: txHash2, Status: 0},
	}

	result := buildReceiptMap(receipts)
	if len(result) != 2 {
		t.Errorf("expected 2 entries, got %d", len(result))
	}
	if result[txHash1].Status != 1 {
		t.Error("expected receipt for txHash1 with status 1")
	}
	if result[txHash2].Status != 0 {
		t.Error("expected receipt for txHash2 with status 0")
	}
}

func TestBuildReceiptMap_SkipsNil(t *testing.T) {
	receipts := []*model.Receipt{
		nil,
		{TxHash: common.HexToHash("0xaaa"), Status: 1},
		nil,
	}

	result := buildReceiptMap(receipts)
	if len(result) != 1 {
		t.Errorf("expected 1 entry (nil skipped), got %d", len(result))
	}
}

// ============================================================================
// getTransactionSender Tests
// ============================================================================

func TestGetTransactionSender_Valid(t *testing.T) {
	// The sender is the one the chain profile recovered (model From).
	expected := common.HexToAddress("0x1234567890123456789012345678901234567890")
	tx := legacyTx()
	tx.From = expected

	sender := getTransactionSender(tx)

	if sender != expected {
		t.Errorf("expected sender %s, got %s", expected.Hex(), sender.Hex())
	}
}

func TestGetTransactionSender_UnsignedReturnsZero(t *testing.T) {
	// A transaction whose sender the profile could not recover has no From
	tx := legacyTx()

	sender := getTransactionSender(tx)
	if sender != (common.Address{}) {
		t.Errorf("expected zero address for unsigned tx, got %s", sender.Hex())
	}
}

// ============================================================================
// Mock implementations
// ============================================================================
