package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/storage"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// storedValue names the stored bytes of one value, in both stores.
type storedValue struct {
	key []byte // Pebble
	sql string // PostgreSQL, taking the hash
	id  common.Hash
}

// corrupt overwrites a stored value with bytes that do not decode.
func corrupt(t *testing.T, ctx context.Context, a *App, v storedValue) {
	t.Helper()
	bad := []byte{0xff, 0xff}
	if !testOnPostgres() {
		kv, ok := a.storage.(interface {
			Put(context.Context, []byte, []byte) error
		})
		require.True(t, ok)
		require.NoError(t, kv.Put(ctx, v.key, bad))
		return
	}
	conn, err := pgx.Connect(ctx, a.config.Database.Postgres.DSN)
	require.NoError(t, err)
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "SET search_path TO "+pgx.Identifier{a.config.Database.Postgres.Schema}.Sanitize())
	require.NoError(t, err)
	tag, err := conn.Exec(ctx, v.sql, bad, v.id.Bytes())
	require.NoError(t, err)
	require.EqualValues(t, 1, tag.RowsAffected(), v.sql)
}

// TestNotificationPayloadV2UndecodableValues: a stored transaction,
// transaction location, receipt, block or orphan that does not decode leaves
// its own bodies null; every other notification goes out, version 1 included.
func TestNotificationPayloadV2UndecodableValues(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	hook := newPayloadHook(t)
	a, svc := startPayloadApp(t, srv, filepath.Join(t.TempDir(), "db"), true, nil)
	defer a.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	require.NoError(t, svc.Start(ctx))
	payloadSetting(t, ctx, svc, hook, "old", notifications.DeliveryDurable, notifications.PayloadV1,
		notifications.EventTypeTransaction, notifications.EventTypeBlock)
	payloadSetting(t, ctx, svc, hook, "new", notifications.DeliveryDurable, notifications.PayloadV2,
		notifications.EventTypeTransaction, notifications.EventTypeBlock)
	require.NoError(t, svc.Stop(ctx))

	head := sc.Chain.Head()
	require.NoError(t, a.fetcher.FetchRange(ctx, 0, head))
	var withTxs []*model.Block // highest first
	total := 0
	for n := head; ; n-- {
		b, err := a.storage.GetBlock(ctx, n)
		require.NoError(t, err)
		total += 1 + len(b.Transactions)
		if len(b.Transactions) > 0 {
			withTxs = append(withTxs, b)
		}
		if n == 0 {
			break
		}
	}
	require.GreaterOrEqual(t, len(withTxs), 6)
	badOrphan, goodOrphan := withTxs[0], withTxs[1]
	keep := goodOrphan.Number - 1
	reorgChain(sc, keep, int(head-keep)+2)
	runUntilStored(t, ctx, a, sc.Chain.Head())
	for n := keep + 1; n <= sc.Chain.Head(); n++ {
		b, err := a.storage.GetBlock(ctx, n)
		require.NoError(t, err)
		total += 1 + len(b.Transactions)
	}

	txBlock, receiptBlock, badBlock, goodBlock := withTxs[2], withTxs[3], withTxs[4], withTxs[5]
	badTx, badReceipt := txBlock.Transactions[0].Hash, receiptBlock.Transactions[0].Hash
	badTxs := map[common.Hash]bool{badTx: true, badReceipt: true}
	values := []storedValue{
		{storage.TransactionKey(txBlock.Number, 0), "UPDATE transactions SET data = $1 WHERE hash = $2", badTx},
		{storage.ReceiptKey(badReceipt), "UPDATE receipts SET data = $1 WHERE tx_hash = $2", badReceipt},
		{storage.BlockKey(badBlock.Number), "UPDATE blocks SET data = $1 WHERE hash = $2", badBlock.Hash},
		{storage.OrphanBlockKey(badOrphan.Hash), "UPDATE orphaned_blocks SET block = $1 WHERE hash = $2", badOrphan.Hash},
	}
	if !testOnPostgres() { // PostgreSQL keeps the location in columns
		located := goodBlock.Transactions[0].Hash
		if len(txBlock.Transactions) > 1 {
			located = txBlock.Transactions[1].Hash
		}
		badTxs[located] = true
		values = append(values, storedValue{key: storage.TransactionHashIndexKey(located)})
	}
	for _, v := range values {
		corrupt(t, ctx, a, v)
	}

	require.NoError(t, svc.Start(ctx))
	defer func() { _ = svc.Stop(context.Background()) }()
	got := hook.wait(t, "new", total)
	assert.Len(t, hook.wait(t, "old", total), total)
	require.Len(t, got, total)

	bodies := map[string]int{}
	for _, p := range got {
		full := hasBody(p.Data)
		if p.EventType == notifications.EventTypeBlock {
			full = string(p.Data) != `{"block":null}`
			switch p.BlockHash {
			case badBlock.Hash, badOrphan.Hash:
				assert.False(t, full, "block %s", p.BlockHash)
				bodies["null block"]++
			case goodBlock.Hash, goodOrphan.Hash:
				assert.True(t, full, "block %s: %s", p.BlockHash, p.Data)
				bodies["block"]++
			}
			continue
		}
		var hash common.Hash
		if h, ok := transactionHashOf(p.Data); ok {
			hash = h
		}
		switch {
		case p.BlockHash == badOrphan.Hash,
			badTxs[hash] && (p.BlockHash == txBlock.Hash || p.BlockHash == receiptBlock.Hash || p.BlockHash == goodBlock.Hash):
			assert.False(t, full, "transaction %s of %s: %s", hash, p.BlockHash, p.Data)
			bodies["null transaction"]++
		case p.BlockHash == goodOrphan.Hash, p.BlockHash == goodBlock.Hash:
			assert.True(t, full, "transaction %s of %s: %s", hash, p.BlockHash, p.Data)
			bodies["transaction"]++
		}
	}
	assert.Equal(t, 2, bodies["null block"])
	assert.Equal(t, 2, bodies["block"])
	assert.GreaterOrEqual(t, bodies["null transaction"], len(badTxs)+1)
	assert.GreaterOrEqual(t, bodies["transaction"], 1)
}

// transactionHashOf reads the transaction hash of a version 2 body.
func transactionHashOf(data json.RawMessage) (common.Hash, bool) {
	var body struct {
		TransactionHash common.Hash `json:"transactionHash"`
	}
	err := json.Unmarshal(data, &body)
	return body.TransactionHash, err == nil
}
