package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// fakeBodies is a BodyReader and orphan reader over maps. It counts reads.
type fakeBodies struct {
	txs      map[common.Hash]*model.Transaction
	locs     map[common.Hash]*port.TxLocation
	receipts map[common.Hash]*model.Receipt
	blocks   map[common.Hash]*model.Block
	orphans  map[common.Hash]*port.OrphanedBlock

	txErr, oneErr, receiptErr, blockErr, orphanErr error
	afterTxs                                       func()
	txOneErrs, receiptOneErrs                      map[common.Hash]error

	txReads, receiptReads, orphanReads, blockReads int
}

func (f *fakeBodies) GetBlockByHash(_ context.Context, h common.Hash) (*model.Block, error) {
	f.blockReads++
	if f.blockErr != nil {
		return nil, f.blockErr
	}
	if b := f.blocks[h]; b != nil {
		return b, nil
	}
	return nil, port.ErrNotFound
}

func (f *fakeBodies) GetTransaction(_ context.Context, h common.Hash) (*model.Transaction, *port.TxLocation, error) {
	if err := f.txOneErrs[h]; err != nil {
		return nil, nil, err
	}
	if f.oneErr != nil && f.txs[h] == nil {
		return nil, nil, f.oneErr
	}
	if tx := f.txs[h]; tx != nil {
		return tx, f.locs[h], nil
	}
	return nil, nil, port.ErrNotFound
}

func (f *fakeBodies) GetTransactions(_ context.Context, hs []common.Hash) ([]*model.Transaction, []*port.TxLocation, error) {
	f.txReads++
	txs, locs := make([]*model.Transaction, len(hs)), make([]*port.TxLocation, len(hs))
	if f.txErr != nil {
		return txs, locs, f.txErr
	}
	var first error
	for i, h := range hs {
		if txs[i], locs[i] = f.txs[h], f.locs[h]; txs[i] == nil && first == nil {
			first = port.ErrNotFound
		}
	}
	if f.afterTxs != nil {
		f.afterTxs()
	}
	return txs, locs, first
}

func (f *fakeBodies) GetReceipts(_ context.Context, hs []common.Hash) ([]*model.Receipt, error) {
	f.receiptReads++
	out := make([]*model.Receipt, len(hs))
	if f.receiptErr != nil {
		return out, f.receiptErr
	}
	var first error
	for i, h := range hs {
		if out[i] = f.receipts[h]; out[i] == nil {
			first = port.ErrNotFound
		}
	}
	return out, first
}

func (f *fakeBodies) GetReceipt(_ context.Context, h common.Hash) (*model.Receipt, error) {
	if err := f.receiptOneErrs[h]; err != nil {
		return nil, err
	}
	if r := f.receipts[h]; r != nil {
		return r, nil
	}
	return nil, port.ErrNotFound
}

func (f *fakeBodies) GetOrphanedBlock(_ context.Context, h common.Hash) (*port.OrphanedBlock, error) {
	f.orphanReads++
	if f.orphanErr != nil {
		return nil, f.orphanErr
	}
	if ob := f.orphans[h]; ob != nil {
		return ob, nil
	}
	return nil, port.ErrNotFound
}

var bodyBlockHash = common.HexToHash("0xb1")

func bodyTx(n byte) (*model.Transaction, *model.Receipt, *port.TxLocation) {
	hash := common.BytesToHash([]byte{0xa0, n})
	to := common.HexToAddress("0x2")
	tx := &model.Transaction{Hash: hash, From: common.HexToAddress("0x1"), To: &to, Value: big.NewInt(5), GasPrice: big.NewInt(7)}
	r := &model.Receipt{TxHash: hash, TxIndex: uint(n), BlockHash: bodyBlockHash, BlockNumber: 9, Status: 1}
	return tx, r, &port.TxLocation{BlockHeight: 9, TxIndex: uint64(n), BlockHash: bodyBlockHash}
}

func newFakeBodies(n int) *fakeBodies {
	f := &fakeBodies{
		txs: map[common.Hash]*model.Transaction{}, locs: map[common.Hash]*port.TxLocation{},
		receipts: map[common.Hash]*model.Receipt{}, blocks: map[common.Hash]*model.Block{},
		orphans: map[common.Hash]*port.OrphanedBlock{},
	}
	for i := range n {
		tx, r, loc := bodyTx(byte(i))
		f.txs[tx.Hash], f.receipts[tx.Hash], f.locs[tx.Hash] = tx, r, loc
	}
	return f
}

// txEntry is the change stream entry of transaction n.
func txEntry(t *testing.T, seq uint64, n byte) port.OutboxEntry {
	t.Helper()
	tx, r, _ := bodyTx(n)
	data, err := events.MarshalEvent(events.NewBlockTransactionEvent(tx, r, 9, bodyBlockHash, uint(n)))
	require.NoError(t, err)
	return port.OutboxEntry{Seq: seq, Type: string(events.EventTypeTransaction), Data: data}
}

func bodyService(t *testing.T, bodies *fakeBodies, settings ...*NotificationSetting) (*NotificationService, *PebbleStorage) {
	t.Helper()
	storage := NewPebbleStorage(newMockKVStore())
	s := NewService(DefaultConfig(), storage, nil, zap.NewNop())
	s.SetBodyReader(bodies)
	for _, st := range settings {
		s.settings[st.ID] = st
	}
	return s, storage
}

func bodySetting(id string, v PayloadVersion) *NotificationSetting {
	return &NotificationSetting{
		ID: id, Type: NotificationTypeWebhook, Enabled: true, PayloadVersion: v,
		EventTypes: []EventType{EventTypeTransaction, EventTypeBlock},
	}
}

func stored(t *testing.T, storage *PebbleStorage) map[string][]*Notification {
	t.Helper()
	all, err := storage.ListNotifications(context.Background(), &NotificationsFilter{Limit: 100})
	require.NoError(t, err)
	out := map[string][]*Notification{}
	for _, n := range all {
		out[n.SettingID] = append(out[n.SettingID], n)
	}
	return out
}

type gotBody struct {
	TransactionHash common.Hash     `json:"transactionHash"`
	Transaction     json.RawMessage `json:"transaction"`
	Receipt         json.RawMessage `json:"receipt"`
}

func decodeBody(t *testing.T, n *Notification) gotBody {
	t.Helper()
	var b gotBody
	require.NoError(t, json.Unmarshal(n.Payload.Data, &b), "%s", n.Payload.Data)
	return b
}

func TestPayloadVersionIsValidated(t *testing.T) {
	for _, v := range []PayloadVersion{"", PayloadV1, PayloadV2} {
		assert.NoError(t, validatePayloadVersion(v))
	}
	for _, v := range []PayloadVersion{"v3", "V2", "2"} {
		assert.Error(t, validatePayloadVersion(v))
	}
	s, _ := bodyService(t, newFakeBodies(0))
	st := bodySetting("a", "v3")
	st.Type, st.Owner = NotificationTypeStream, "o"
	assert.ErrorContains(t, s.validateSetting(st), "payloadVersion")
}

func TestBatchReadsBodiesOnceForEverySetting(t *testing.T) {
	bodies := newFakeBodies(3)
	s, storage := bodyService(t, bodies, bodySetting("old", ""), bodySetting("a", PayloadV2), bodySetting("b", PayloadV2))
	require.NoError(t, s.handleBatch(context.Background(), []port.OutboxEntry{txEntry(t, 1, 0), txEntry(t, 2, 1), txEntry(t, 3, 2)}))

	assert.Equal(t, 1, bodies.txReads)
	assert.Equal(t, 1, bodies.receiptReads)
	assert.Zero(t, bodies.orphanReads)
	got := stored(t, storage)
	require.Len(t, got["a"], 3)
	require.Len(t, got["old"], 3)
	byHash := map[common.Hash]string{}
	for _, n := range got["a"] {
		b := decodeBody(t, n)
		assert.Contains(t, string(b.Transaction), `"gasPrice":"0x7"`)
		assert.Contains(t, string(b.Receipt), `"status":"0x1"`)
		assert.Equal(t, PayloadV2, n.Payload.PayloadVersion)
		byHash[b.TransactionHash] = string(n.Payload.Data)
	}
	for _, n := range got["b"] {
		assert.Equal(t, byHash[decodeBody(t, n).TransactionHash], string(n.Payload.Data))
	}
	for _, n := range got["old"] {
		assert.Empty(t, n.Payload.PayloadVersion)
		assert.Contains(t, string(n.Payload.Data), `"Hash"`)
		raw, err := json.Marshal(n.Payload)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "payload_version")
	}
}

func TestNoReadWithoutAMatchingVersion2Setting(t *testing.T) {
	bodies := newFakeBodies(1)
	filtered := bodySetting("filtered", PayloadV2)
	filtered.Condition = `tx.value == "nothing"`
	s, storage := bodyService(t, bodies, bodySetting("old", PayloadV1), filtered)
	require.NoError(t, s.handleBatch(context.Background(), []port.OutboxEntry{txEntry(t, 1, 0)}))
	assert.Zero(t, bodies.txReads+bodies.receiptReads+bodies.blockReads)
	assert.Len(t, stored(t, storage)["old"], 1)
	assert.Empty(t, stored(t, storage)["filtered"])
}

func TestStoreFailureRetriesTheBatchWithoutDuplicates(t *testing.T) {
	broken := errors.New("broken")
	for name, fail := range map[string]func(*fakeBodies){
		"transactions": func(f *fakeBodies) { f.txErr = broken },
		"receipts":     func(f *fakeBodies) { f.receiptErr = broken },
		"orphan":       func(f *fakeBodies) { clear(f.txs); f.orphanErr = broken },
		// The batch reported "not found" first; a later item's failure
		// shows only when it is read alone.
		"hidden behind not found": func(f *fakeBodies) { clear(f.txs); f.oneErr = broken },
	} {
		t.Run(name, func(t *testing.T) {
			bodies := newFakeBodies(1)
			fail(bodies)
			s, storage := bodyService(t, bodies, bodySetting("old", ""), bodySetting("new", PayloadV2))
			batch := []port.OutboxEntry{txEntry(t, 1, 0)}
			require.ErrorIs(t, s.handleBatch(context.Background(), batch), broken)
			assert.Empty(t, stored(t, storage), "nothing is sent before the bodies are read")

			healthy := newFakeBodies(1)
			s.SetBodyReader(healthy)
			require.NoError(t, s.handleBatch(context.Background(), batch))
			require.NoError(t, s.handleBatch(context.Background(), batch))
			assert.Len(t, stored(t, storage)["old"], 1)
			assert.Len(t, stored(t, storage)["new"], 1)
		})
	}
}

// orphanOf removes the fake's transactions from the indexed chain into the
// orphan store.
func orphanOf(f *fakeBodies, n int) {
	ob := &port.OrphanedBlock{Block: &model.Block{Hash: bodyBlockHash, Number: 9}}
	for i := range n {
		tx, r, _ := bodyTx(byte(i))
		ob.Block.Transactions = append(ob.Block.Transactions, tx)
		ob.Receipts = append(ob.Receipts, r)
		delete(f.txs, tx.Hash)
		delete(f.receipts, tx.Hash)
	}
	f.orphans[bodyBlockHash] = ob
}

func TestBodiesOfRemovedBlocksComeFromTheOrphanStore(t *testing.T) {
	entries := func(t *testing.T) []port.OutboxEntry {
		return []port.OutboxEntry{txEntry(t, 1, 0), txEntry(t, 2, 1)}
	}
	run := func(t *testing.T, bodies *fakeBodies) []*Notification {
		s, storage := bodyService(t, bodies, bodySetting("new", PayloadV2))
		require.NoError(t, s.handleBatch(context.Background(), entries(t)))
		got := stored(t, storage)["new"]
		require.Len(t, got, 2)
		return got
	}

	t.Run("before the read", func(t *testing.T) {
		bodies := newFakeBodies(2)
		orphanOf(bodies, 2)
		for _, n := range run(t, bodies) {
			b := decodeBody(t, n)
			assert.Contains(t, string(b.Transaction), bodyBlockHash.Hex())
			assert.NotEqual(t, "null", string(b.Receipt))
		}
		assert.Equal(t, 1, bodies.orphanReads, "once per block")
	})
	t.Run("between the reads", func(t *testing.T) {
		bodies := newFakeBodies(2)
		bodies.afterTxs = func() { orphanOf(bodies, 2) }
		for _, n := range run(t, bodies) {
			assert.NotEqual(t, "null", string(decodeBody(t, n).Receipt))
		}
	})
	t.Run("indexed again in another block", func(t *testing.T) {
		bodies := newFakeBodies(2)
		orphanOf(bodies, 2)
		for i := range 2 {
			tx, r, loc := bodyTx(byte(i))
			loc.BlockHash, r.BlockHash = common.HexToHash("0xc2"), common.HexToHash("0xc2")
			bodies.txs[tx.Hash], bodies.receipts[tx.Hash], bodies.locs[tx.Hash] = tx, r, loc
		}
		for _, n := range run(t, bodies) {
			assert.Contains(t, string(decodeBody(t, n).Transaction), bodyBlockHash.Hex())
		}
	})
	t.Run("kept nowhere", func(t *testing.T) {
		bodies := newFakeBodies(0)
		for _, n := range run(t, bodies) {
			b := decodeBody(t, n)
			assert.Equal(t, "null", string(b.Transaction))
			assert.Equal(t, "null", string(b.Receipt))
			assert.NotZero(t, b.TransactionHash)
		}
	})
}

func TestBlockAndOtherBodies(t *testing.T) {
	blockEntry := func(t *testing.T, hash common.Hash) port.OutboxEntry {
		data, err := events.MarshalEvent(events.NewBlockEvent(&model.Block{Hash: hash, Number: 9}))
		require.NoError(t, err)
		return port.OutboxEntry{Seq: 1, Type: string(events.EventTypeBlock), Data: data}
	}
	body := func(t *testing.T, bodies *fakeBodies) string {
		s, storage := bodyService(t, bodies, bodySetting("new", PayloadV2))
		require.NoError(t, s.handleBatch(context.Background(), []port.OutboxEntry{blockEntry(t, bodyBlockHash)}))
		return string(stored(t, storage)["new"][0].Payload.Data)
	}
	live := newFakeBodies(0)
	live.blocks[bodyBlockHash] = &model.Block{Hash: bodyBlockHash, Number: 9}
	assert.Contains(t, body(t, live), `"hash":"`+bodyBlockHash.Hex()+`"`)
	removed := newFakeBodies(0)
	orphanOf(removed, 1)
	assert.Contains(t, body(t, removed), `"hash":"`+bodyBlockHash.Hex()+`"`)
	assert.Equal(t, `{"block":null}`, body(t, newFakeBodies(0)))

	failing := newFakeBodies(0)
	failing.blockErr = errors.New("broken")
	s, _ := bodyService(t, failing, bodySetting("new", PayloadV2))
	assert.ErrorIs(t, s.handleBatch(context.Background(), []port.OutboxEntry{blockEntry(t, bodyBlockHash)}), failing.blockErr)

	// The event is the body of a log and of a reorganization.
	reorg := &events.ReorgEvent{Seq: 2, ForkNumber: 10, ForkHash: bodyBlockHash, OldHead: 11,
		Removed: []events.BlockRef{{Number: 11, Hash: bodyBlockHash}}}
	h := bodyBlockHash.Hex()
	assert.Equal(t, `{"seq":"0x2","forkNumber":"0xa","forkHash":"`+h+`","oldHead":"0xb","removed":[{"number":"0xb","hash":"`+h+`"}]}`,
		string(s.encodeBody(reorg, bodySource{})))
	log := events.NewLogEvent(&types.Log{Address: common.HexToAddress("0xab"), BlockNumber: 16, Removed: true})
	data := string(s.encodeBody(log, bodySource{}))
	assert.Contains(t, data, `"blockNumber":"0x10"`)
	assert.Contains(t, data, `"removed":true`)

	// A pending transaction is in no block and has no receipt.
	to := common.HexToAddress("0x2")
	pending := events.NewTransactionEvent(types.NewTx(&types.LegacyTx{To: &to, Value: big.NewInt(1), GasPrice: big.NewInt(1)}),
		0, common.Hash{}, 0, common.HexToAddress("0x1"), nil)
	src, held := heldSource(pending)
	require.True(t, held)
	data = string(s.encodeBody(pending, src))
	assert.Contains(t, data, `"blockHash":null`)
	assert.Contains(t, data, `"from":"0x0000000000000000000000000000000000000001"`)
	assert.Contains(t, data, `"receipt":null`)
}

func TestVersion2TestNotification(t *testing.T) {
	s, _ := bodyService(t, newFakeBodies(0))
	assert.Equal(t, PayloadV2, s.testNotification(bodySetting("a", PayloadV2), NotificationTypeWebhook).Payload.PayloadVersion)
	assert.Empty(t, s.testNotification(bodySetting("a", PayloadV1), NotificationTypeWebhook).Payload.PayloadVersion)
}

func TestSlackSummaryOfVersion2(t *testing.T) {
	h := NewSlackHandler(nil, zap.NewNop())
	fields := func(kind EventType, data string) string {
		var out []SlackField
		h.addEventSpecificFields(&out, &Notification{EventType: kind, Payload: &EventPayload{
			PayloadVersion: PayloadV2, Data: json.RawMessage(data),
		}})
		raw, err := json.Marshal(out)
		require.NoError(t, err)
		return string(raw)
	}
	tx := fields(EventTypeTransaction, `{"transaction":{"from":"0x1","to":"0x2","value":"0xa"},"receipt":{"contractAddress":null}}`)
	for _, want := range []string{"`0x1`", "`0x2`", `"10"`} {
		assert.Contains(t, tx, want)
	}
	creation := fields(EventTypeContractCreation, `{"transaction":{"from":"0x1","to":null,"value":"0x0"},"receipt":{"contractAddress":"0x3"}}`)
	assert.Contains(t, creation, "`0x3`")
	assert.NotContains(t, creation, `"To"`)
	assert.NotContains(t, creation, `"Value"`)
	assert.Contains(t, fields(EventTypeTokenTransfer, `{"address":"0x4","topics":[]}`), "`0x4`")
	for _, data := range []string{`{"transaction":null,"receipt":null}`, `{"test":true}`, `null`} {
		assert.Equal(t, "null", fields(EventTypeContractCreation, data), data)
	}
}

func TestEmailCutsOnlyVersion2Data(t *testing.T) {
	h := NewEmailHandler(&EmailConfig{}, zap.NewNop())
	data := json.RawMessage(`{"input":"` + strings.Repeat("a", 100<<10) + `TAIL"}`)
	body := func(v PayloadVersion) string {
		out, err := h.buildDefaultBody(&Notification{Payload: &EventPayload{PayloadVersion: v, Data: data}})
		require.NoError(t, err)
		return out
	}
	assert.Contains(t, body(""), "TAIL")
	assert.NotContains(t, body(""), "cut after")
	assert.NotContains(t, body(PayloadV2), "TAIL")
	assert.Contains(t, body(PayloadV2), "Event data cut after 64 KiB.")
}

func TestStreamQueueIsBoundedByBytes(t *testing.T) {
	streams := NewStreams(2)
	open := func() *Stream {
		c, err := streams.Open("o")
		require.NoError(t, err)
		return c
	}
	ended := func(c *Stream) bool {
		select {
		case <-c.Done():
			return c.Overflowed()
		default:
			return false
		}
	}
	large := make([]byte, streamBufferBytes+1)
	half := make([]byte, streamBufferBytes/2)

	reading := open()
	for range 4 { // a reader that keeps up is never ended
		require.Equal(t, 1, streams.send("o", large), "a larger message to an idle reader is delivered")
		reading.Dequeued(<-reading.Messages())
	}
	slow := open()
	require.Equal(t, 2, streams.send("o", half))
	reading.Dequeued(<-reading.Messages())
	require.Equal(t, 2, streams.send("o", half))
	reading.Dequeued(<-reading.Messages())
	require.Equal(t, 1, streams.send("o", []byte("x")), "the connection over the bound is ended")
	assert.True(t, ended(slow))
	assert.False(t, ended(reading))
}

// TestStreamByteBoundUnderConcurrency: several senders and a reader leave
// the queue's byte count at what still waits.
func TestStreamByteBoundUnderConcurrency(t *testing.T) {
	streams := NewStreams(1)
	c, err := streams.Open("o")
	require.NoError(t, err)
	stop, read := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(read)
		for {
			select {
			case m := <-c.Messages():
				c.Dequeued(m)
			case <-stop:
				return
			}
		}
	}()
	msg := make([]byte, streamBufferBytes/4)
	var senders sync.WaitGroup
	for range 4 {
		senders.Add(1)
		go func() {
			defer senders.Done()
			for range 20 {
				streams.send("o", msg)
			}
		}()
	}
	senders.Wait()
	close(stop)
	<-read
	waiting := int64(len(c.messages)) * int64(len(msg))
	assert.Equal(t, waiting, c.queued.Load())
	assert.LessOrEqual(t, waiting, int64(streamBufferBytes))
}

// failingOnce is a webhook handler that refuses the first delivery and keeps
// the data of every attempt.
type failingOnce struct{ data []string }

func (h *failingOnce) Type() NotificationType              { return NotificationTypeWebhook }
func (h *failingOnce) Validate(*NotificationSetting) error { return nil }

func (h *failingOnce) Deliver(_ context.Context, n *Notification, _ *NotificationSetting) (*DeliveryResult, error) {
	h.data = append(h.data, string(n.Payload.Data))
	return &DeliveryResult{Success: len(h.data) > 1}, nil
}

// TestStreamRetryAndHistoryCarryVersion2: every channel of a setting gets
// the same version 2 payload, and a retried delivery sends the stored one.
func TestStreamRetryAndHistoryCarryVersion2(t *testing.T) {
	setting := bodySetting("new", PayloadV2)
	setting.Type, setting.Channels, setting.Owner = NotificationTypeStream, []NotificationType{NotificationTypeWebhook}, "o"
	s, storage := bodyService(t, newFakeBodies(1), setting)
	s.workCtx = context.Background()
	handler := &failingOnce{}
	s.RegisterHandler(handler)
	conn, err := s.Streams().Open("o")
	require.NoError(t, err)

	require.NoError(t, s.handleBatch(context.Background(), []port.OutboxEntry{txEntry(t, 1, 0)}))
	var msg StreamMessage
	require.NoError(t, json.Unmarshal(<-conn.Messages(), &msg))
	assert.Equal(t, PayloadV2, msg.Notification.Payload.PayloadVersion)

	n := <-s.queue
	s.processNotification(n)
	s.processNotification(n)
	require.Len(t, handler.data, 2)
	for _, data := range handler.data {
		assert.JSONEq(t, string(msg.Notification.Payload.Data), data)
	}
	kept, err := storage.GetNotification(context.Background(), n.ID)
	require.NoError(t, err)
	assert.Equal(t, DeliveryStatusSent, kept.Status)
	assert.Equal(t, PayloadV2, kept.Payload.PayloadVersion)
	history, err := storage.GetDeliveryHistory(context.Background(), n.ID)
	require.NoError(t, err)
	assert.Len(t, history, 2)
}

// badBytes is the failure of a stored value that does not decode.
var badBytes = &model.DecodeError{Err: errors.New("bad bytes")}

func TestOnlyUndecodableValuesAreLeftOut(t *testing.T) {
	broken := errors.New("broken")
	h0, h1 := common.BytesToHash([]byte{0xa0, 0}), common.BytesToHash([]byte{0xa0, 1})
	blockHash := common.HexToHash("0xd1")
	blockEntry := func(t *testing.T) port.OutboxEntry {
		data, err := events.MarshalEvent(events.NewBlockEvent(&model.Block{Hash: blockHash, Number: 9}))
		require.NoError(t, err)
		return port.OutboxEntry{Seq: 3, Type: string(events.EventTypeBlock), Data: data}
	}
	run := func(t *testing.T, fail func(*fakeBodies)) (map[string][]*Notification, []string, error) {
		bodies := newFakeBodies(2)
		fail(bodies)
		core, logs := observer.New(zap.ErrorLevel)
		s, storage := bodyService(t, bodies, bodySetting("old", ""), bodySetting("new", PayloadV2))
		s.logger = zap.New(core)
		err := s.handleBatch(context.Background(), []port.OutboxEntry{txEntry(t, 1, 0), txEntry(t, 2, 1), blockEntry(t)})
		var named []string
		for _, e := range logs.All() {
			named = append(named, fmt.Sprint(e.ContextMap()["hash"]))
		}
		return stored(t, storage), named, err
	}

	// Another attempt would meet these again: the body is null, the rest go out.
	wrapped := fmt.Errorf("failed to decode: %w", badBytes)
	for name, c := range map[string]struct {
		fail func(*fakeBodies)
		bad  common.Hash
	}{
		"transaction": {func(f *fakeBodies) { f.txErr, f.txOneErrs = wrapped, map[common.Hash]error{h0: wrapped} }, h0},
		"receipt":     {func(f *fakeBodies) { f.receiptErr, f.receiptOneErrs = wrapped, map[common.Hash]error{h0: wrapped} }, h0},
		"block":       {func(f *fakeBodies) { f.blockErr = wrapped }, blockHash},
		"orphan": {func(f *fakeBodies) {
			delete(f.txs, h0)
			f.orphanErr = wrapped
		}, h0},
	} {
		t.Run(name, func(t *testing.T) {
			got, named, err := run(t, c.fail)
			require.NoError(t, err)
			require.Len(t, got["old"], 3)
			require.Len(t, got["new"], 3)
			good := 0
			for _, n := range got["new"] {
				if n.EventType == EventTypeTransaction && decodeBody(t, n).TransactionHash == h1 {
					assert.NotEqual(t, "null", string(decodeBody(t, n).Receipt))
					good++
				}
			}
			assert.Equal(t, 1, good)
			want := c.bad
			if name == "orphan" {
				want = bodyBlockHash
			}
			assert.Contains(t, named, want.Hex())
			assert.Len(t, slices.Compact(slices.Sorted(slices.Values(named))), len(named), "logged once: %v", named)
		})
	}

	// Another attempt may succeed: nothing is sent.
	for name, c := range map[string]struct {
		fail func(*fakeBodies)
		want error
	}{
		"transient beside an undecodable transaction": {func(f *fakeBodies) {
			f.txErr, f.txOneErrs = badBytes, map[common.Hash]error{h0: badBytes, h1: broken}
		}, broken},
		"transient beside an undecodable receipt": {func(f *fakeBodies) {
			f.receiptErr, f.receiptOneErrs = badBytes, map[common.Hash]error{h0: badBytes, h1: broken}
		}, broken},
		"store failure around a decode failure": {func(f *fakeBodies) { f.blockErr = &port.StoreError{Cause: badBytes} }, badBytes},
		"ended context":                         {func(f *fakeBodies) { f.blockErr = context.Canceled }, context.Canceled},
		"port sentinel":                         {func(f *fakeBodies) { f.blockErr = port.ErrExecutionRewinding }, port.ErrExecutionRewinding},
		"orphan store failure":                  {func(f *fakeBodies) { f.orphanErr = &port.StoreError{Cause: broken} }, broken},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := run(t, c.fail)
			require.ErrorIs(t, err, c.want)
			assert.Empty(t, got)
		})
	}
}

// A batch is delivered in chunks, so that the bodies held at once are
// bounded. A failed read sends nothing twice, streams included.
func TestLargeBatchIsDeliveredInChunks(t *testing.T) {
	const n = 2*bodyChunk + 2
	var batch []port.OutboxEntry
	for i := range n {
		batch = append(batch, txEntry(t, uint64(i+1), byte(i)))
	}
	broken := errors.New("broken")
	bodies := newFakeBodies(n)
	bodies.afterTxs = func() { bodies.txErr = broken } // the second read fails
	stream := bodySetting("stream", PayloadV2)
	stream.Type, stream.Owner = NotificationTypeStream, "o"
	s, storage := bodyService(t, bodies, bodySetting("old", ""), bodySetting("new", PayloadV2), stream)
	conn, err := s.Streams().Open("o")
	require.NoError(t, err)
	require.ErrorIs(t, s.handleBatch(context.Background(), batch), broken)
	assert.Len(t, conn.Messages(), bodyChunk)
	count := func() map[string]int {
		all, err := storage.ListNotifications(context.Background(), &NotificationsFilter{Limit: 4 * n})
		require.NoError(t, err)
		out := map[string]int{}
		for _, x := range all {
			out[x.SettingID]++
		}
		return out
	}
	assert.Equal(t, map[string]int{"old": bodyChunk, "new": bodyChunk}, count())

	healthy := newFakeBodies(n)
	s.SetBodyReader(healthy)
	require.NoError(t, s.handleBatch(context.Background(), batch))
	assert.Equal(t, map[string]int{"old": n, "new": n}, count())
	assert.Len(t, conn.Messages(), n, "the delivered chunk is not sent again")
	assert.Equal(t, 2, healthy.txReads)
}

// conditionSetting is a version 1 stream setting with a condition.
func conditionSetting(id, condition string) *NotificationSetting {
	st := bodySetting(id, "")
	st.Type, st.Owner, st.Condition = NotificationTypeStream, "o", condition
	return st
}

// TestConditionErrorsCountOncePerEvent: a batch delivered again after its
// bodies could not be read reports an event's expression error once.
func TestConditionErrorsCountOncePerEvent(t *testing.T) {
	broken := errors.New("broken")
	bodies := newFakeBodies(1)
	bodies.txErr = broken
	failing := conditionSetting("failing", `bigCmp(tx.hash + "x", 1) > 0`) // never an integer
	s, storage := bodyService(t, bodies, failing, bodySetting("new", PayloadV2))
	require.NoError(t, storage.SaveSetting(context.Background(), failing))
	conn, err := s.Streams().Open("o")
	require.NoError(t, err)
	batch := []port.OutboxEntry{txEntry(t, 1, 0)}
	for range 2 * maxExpressionErrors {
		require.ErrorIs(t, s.handleBatch(context.Background(), batch), broken)
	}
	assert.Empty(t, conn.Messages(), "nothing is told before the batch can be delivered")

	bodies.txErr = nil
	require.NoError(t, s.handleBatch(context.Background(), batch))
	require.Len(t, conn.Messages(), 1)
	assert.Equal(t, StreamError, decodeStream(t, conn).Type)
	assert.Equal(t, 1, s.exprErrors["failing"])
	assert.True(t, s.settings["failing"].Enabled)
}

// TestConditionOutcomesKeepTheOrderOfEvents: notifications and expression
// errors of one chunk are told in the order of their events, an event the
// condition refuses ends a run of errors, and a setting disabled by a run
// gets nothing more from the chunk.
func TestConditionOutcomesKeepTheOrderOfEvents(t *testing.T) {
	const n = 3*maxExpressionErrors + 3
	// Errors on every value but 5 (notify) and 6 (skip).
	st := conditionSetting("s", `tx.value == "5" || (tx.value != "6" && bigCmp(tx.hash + "x", 1) > 0)`)
	run := func(t *testing.T, values []int64) (*NotificationService, []string) {
		s, storage := bodyService(t, newFakeBodies(0), st)
		require.NoError(t, storage.SaveSetting(context.Background(), st))
		conn, err := s.Streams().Open("o")
		require.NoError(t, err)
		var batch []port.OutboxEntry
		for i, value := range values {
			tx, r, _ := bodyTx(byte(i))
			tx.Value = big.NewInt(value)
			data, err := events.MarshalEvent(events.NewBlockTransactionEvent(tx, r, 9, bodyBlockHash, uint(i)))
			require.NoError(t, err)
			batch = append(batch, port.OutboxEntry{Seq: uint64(i + 1), Type: string(events.EventTypeTransaction), Data: data})
		}
		require.NoError(t, s.handleBatch(context.Background(), batch))
		var got []string
		for len(conn.Messages()) > 0 {
			got = append(got, decodeStream(t, conn).Type)
		}
		return s, got
	}
	t.Run("order", func(t *testing.T) {
		_, got := run(t, []int64{5, 0, 5})
		assert.Equal(t, []string{StreamNotification, StreamError, StreamNotification}, got)
	})
	t.Run("a refusal ends the run", func(t *testing.T) {
		values := make([]int64, n)
		for i := range values {
			if i%maxExpressionErrors == maxExpressionErrors-1 {
				values[i] = 6
			}
		}
		s, got := run(t, values)
		assert.Len(t, got, n-3)
		assert.True(t, s.settings["s"].Enabled)
	})
	t.Run("disabled within the chunk", func(t *testing.T) {
		values := make([]int64, n)
		values[n-1] = 5
		s, got := run(t, values)
		assert.Len(t, got, maxExpressionErrors)
		assert.False(t, s.settings["s"].Enabled)
	})
}

// TestReorganizationBetweenReads: a value read for another block than the
// event's is not used; the removed block answers.
func TestReorganizationBetweenReads(t *testing.T) {
	other := common.HexToHash("0xc2")
	hash := func() common.Hash { tx, _, _ := bodyTx(0); return tx.Hash }()
	for name, change := range map[string]func(f *fakeBodies){
		"only the location moved": func(f *fakeBodies) { f.locs[hash].BlockHash = other },
		"only the receipt moved":  func(f *fakeBodies) { f.receipts[hash].BlockHash = other },
		"another transaction":     func(f *fakeBodies) { f.txs[hash].Hash = other },
		"another receipt":         func(f *fakeBodies) { f.receipts[hash].TxHash = other },
	} {
		t.Run(name, func(t *testing.T) {
			bodies := newFakeBodies(1)
			orphanOf(bodies, 1)
			tx, r, loc := bodyTx(0)
			bodies.txs[hash], bodies.receipts[hash], bodies.locs[hash] = tx, r, loc
			change(bodies)
			s, storage := bodyService(t, bodies, bodySetting("new", PayloadV2))
			require.NoError(t, s.handleBatch(context.Background(), []port.OutboxEntry{txEntry(t, 1, 0)}))
			got := stored(t, storage)["new"]
			require.Len(t, got, 1)
			b := decodeBody(t, got[0])
			for _, part := range []json.RawMessage{b.Transaction, b.Receipt} {
				assert.Contains(t, string(part), bodyBlockHash.Hex())
				assert.Contains(t, string(part), hash.Hex())
				assert.NotContains(t, string(part), other.Hex())
			}
			assert.Equal(t, 1, bodies.orphanReads)
		})
	}
	t.Run("another block", func(t *testing.T) {
		bodies := newFakeBodies(0)
		orphanOf(bodies, 0)
		bodies.blocks[bodyBlockHash] = &model.Block{Hash: other, Number: 9}
		s, storage := bodyService(t, bodies, bodySetting("new", PayloadV2))
		data, err := events.MarshalEvent(events.NewBlockEvent(&model.Block{Hash: bodyBlockHash, Number: 9}))
		require.NoError(t, err)
		require.NoError(t, s.handleBatch(context.Background(), []port.OutboxEntry{{Seq: 1, Type: string(events.EventTypeBlock), Data: data}}))
		got := stored(t, storage)["new"]
		require.Len(t, got, 1)
		assert.Contains(t, string(got[0].Payload.Data), bodyBlockHash.Hex())
		assert.NotContains(t, string(got[0].Payload.Data), other.Hex())
	})
}

// TestRefusedStreamMessageGivesItsBytesBack: a message the full queue
// refuses does not count against the byte bound.
func TestRefusedStreamMessageGivesItsBytesBack(t *testing.T) {
	c := &Stream{messages: make(chan []byte, 1)}
	require.True(t, c.offer([]byte("one")))
	require.False(t, c.offer([]byte("two")), "the queue holds one message")
	assert.EqualValues(t, len("one"), c.queued.Load())
}

// refusingStore refuses to store notifications of a setting while told to.
type refusingStore struct {
	Storage
	refuse error
}

func (r *refusingStore) SaveNotification(ctx context.Context, n *Notification) error {
	if r.refuse != nil {
		return r.refuse
	}
	return r.Storage.SaveNotification(ctx, n)
}

// TestConditionErrorsCountOnceWhenSendingFails: neither a chunk sent again
// after a notification could not be stored nor a batch delivered again after
// it succeeded counts or reports an error twice.
func TestConditionErrorsCountOnceWhenSendingFails(t *testing.T) {
	failing := conditionSetting("failing", `bigCmp(tx.hash + "x", 1) > 0`)
	s, storage := bodyService(t, newFakeBodies(0), failing, bodySetting("hook", ""))
	require.NoError(t, storage.SaveSetting(context.Background(), failing))
	store := &refusingStore{Storage: storage, refuse: errors.New("broken")}
	s.storage = store
	conn, err := s.Streams().Open("o")
	require.NoError(t, err)
	batch := []port.OutboxEntry{txEntry(t, 1, 0), txEntry(t, 2, 1)}
	for range 2 * maxExpressionErrors {
		require.ErrorIs(t, s.handleBatch(context.Background(), batch), store.refuse)
	}
	store.refuse = nil
	for range maxExpressionErrors {
		require.NoError(t, s.handleBatch(context.Background(), batch))
	}
	assert.Len(t, conn.Messages(), len(batch))
	assert.Equal(t, len(batch), s.exprErrors["failing"])
	assert.True(t, s.settings["failing"].Enabled)
	assert.Len(t, stored(t, storage)["hook"], len(batch))
}

// TestFastSettingStopsWhenDisabled: the fast path evaluates a setting its
// errors disabled on no further event of the block.
func TestFastSettingStopsWhenDisabled(t *testing.T) {
	st := conditionSetting("s", `tx.value == "5" || bigCmp(tx.hash + "x", 1) > 0`)
	st.Delivery = DeliveryFast
	s, storage := bodyService(t, newFakeBodies(0), st)
	require.NoError(t, storage.SaveSetting(context.Background(), st))
	conn, err := s.Streams().Open("o")
	require.NoError(t, err)
	var evs []events.Event
	for i := range maxExpressionErrors + 1 {
		tx, r, _ := bodyTx(byte(i))
		tx.Value = big.NewInt(int64(i / maxExpressionErrors * 5)) // only the last notifies
		evs = append(evs, events.NewBlockTransactionEvent(tx, r, 9, bodyBlockHash, uint(i)))
	}
	require.NoError(t, s.notifyFast(context.Background(), evs))
	assert.Len(t, conn.Messages(), maxExpressionErrors)
	assert.False(t, s.settings["s"].Enabled)
}
