package notifications

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/events"
)

// panicStore panics on the first call of the operation it names.
type panicStore struct {
	Storage
	op    string
	fired atomic.Bool
	calls atomic.Int32
}

func (s *panicStore) at(op string) {
	if op != s.op {
		return
	}
	s.calls.Add(1)
	if s.fired.CompareAndSwap(false, true) {
		panic("secret " + op + " value")
	}
}

func (s *panicStore) SaveNotification(ctx context.Context, n *Notification) error {
	s.at("save")
	return s.Storage.SaveNotification(ctx, n)
}

func (s *panicStore) GetPendingNotifications(ctx context.Context, limit int) ([]*Notification, error) {
	s.at("pending")
	return s.Storage.GetPendingNotifications(ctx, limit)
}

func (s *panicStore) ListSettings(ctx context.Context, f *SettingsFilter) ([]*NotificationSetting, error) {
	// The first call is Start's, on the caller's goroutine.
	if s.op == "reload" && s.calls.Add(1) == 2 {
		panic("secret reload value")
	}
	return s.Storage.ListSettings(ctx, f)
}

func (s *panicStore) CleanupOldHistory(ctx context.Context, before time.Time) (int64, error) {
	s.at("cleanup")
	return s.Storage.CleanupOldHistory(ctx, before)
}

// panicHandler panics on every delivery to the URL it names, and records the
// other deliveries.
type panicHandler struct {
	countingHandler
	url   string
	tries atomic.Int32
}

func (h *panicHandler) Deliver(ctx context.Context, n *Notification, s *NotificationSetting) (*DeliveryResult, error) {
	if s.Destination.WebhookURL == h.url {
		h.tries.Add(1)
		panic("secret delivery value")
	}
	return h.countingHandler.Deliver(ctx, n, s)
}

// panicFixture is a running service whose errors are recorded.
type panicFixture struct {
	svc     *NotificationService
	store   *panicStore
	handler *panicHandler
	logs    *observer.ObservedLogs
}

func newPanicFixture(t *testing.T, op string, configure func(*NotificationService)) *panicFixture {
	t.Helper()
	core, logs := observer.New(zap.ErrorLevel)
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.Queue.Workers = 1
	cfg.Queue.FlushInterval = 5 * time.Millisecond
	cfg.Retry.MaxAttempts = 2
	cfg.Retry.InitialDelay = time.Millisecond
	cfg.Retry.MaxDelay = time.Millisecond
	f := &panicFixture{
		store:   &panicStore{Storage: newStreamFixture(t).store, op: op},
		handler: &panicHandler{countingHandler: countingHandler{got: map[uint64]int{}}, url: "http://127.0.0.1/broken"},
		logs:    logs,
	}
	f.svc = NewService(cfg, f.store, nil, zap.New(core))
	f.svc.RegisterHandler(f.handler)
	if configure != nil {
		configure(f.svc)
	}
	require.NoError(t, f.svc.Start(context.Background()))
	t.Cleanup(func() { stopService(t, f.svc) })
	return f
}

func (f *panicFixture) setting(t *testing.T, id, url string, delivery Delivery) {
	t.Helper()
	_, err := f.svc.CreateSetting(context.Background(), &NotificationSetting{
		ID: id, Name: id, Type: NotificationTypeWebhook, Enabled: true, Delivery: delivery,
		EventTypes:  []EventType{EventTypeLog},
		Destination: Destination{WebhookURL: url},
	})
	require.NoError(t, err)
}

func probeLog(seq uint64) events.Event {
	ev := events.NewLogEvent(&types.Log{Address: common.Address{0xaa}, BlockNumber: seq, Index: uint(seq)})
	ev.SetSequence(seq)
	return ev
}

// requireDelivered waits until the handler was given the event of sequence seq.
func (f *panicFixture) requireDelivered(t *testing.T, seq uint64) {
	t.Helper()
	require.Eventually(t, func() bool {
		f.handler.mu.Lock()
		defer f.handler.mu.Unlock()
		return f.handler.got[seq] > 0
	}, 5*time.Second, time.Millisecond)
}

func (f *panicFixture) requireOnePanicLog(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return f.logs.Len() > 0 }, 5*time.Second, time.Millisecond)
	entries := f.logs.All()
	require.Len(t, entries, 1)
	assert.NotEmpty(t, entries[0].ContextMap()["stack"])
}

// TestDeliveryPanicIsAFailedAttempt: a panic while delivering a notification
// counts as an attempt, so it is retried and then given up, and the worker
// delivers the others.
func TestDeliveryPanicIsAFailedAttempt(t *testing.T) {
	f := newPanicFixture(t, "", nil)
	f.setting(t, "broken", f.handler.url, DeliveryDurable)
	require.NoError(t, f.svc.notify(context.Background(), probeLog(1)))

	var failed []*Notification
	require.Eventually(t, func() bool {
		failed, _ = f.store.ListNotifications(context.Background(), &NotificationsFilter{Status: []DeliveryStatus{DeliveryStatusFailed}})
		return len(failed) == 1
	}, 5*time.Second, time.Millisecond)
	assert.Equal(t, int32(2), f.handler.tries.Load())
	assert.Equal(t, 2, failed[0].RetryCount)
	assert.Equal(t, "internal error", failed[0].Error)
	require.Eventually(t, func() bool {
		f.svc.inflightMu.Lock()
		defer f.svc.inflightMu.Unlock()
		return len(f.svc.inflight) == 0
	}, time.Second, time.Millisecond)

	entries := f.logs.All()
	require.Len(t, entries, 2, "one per attempt")
	for _, e := range entries {
		assert.NotEmpty(t, e.ContextMap()["stack"])
	}

	f.setting(t, "good", "http://127.0.0.1/good", DeliveryDurable)
	require.NoError(t, f.svc.notify(context.Background(), probeLog(2)))
	f.requireDelivered(t, 2)
}

// TestFastBlockPanicGoesOnWithTheNext: a panic on a block of the fast path is
// logged with its height, and the next block is evaluated.
func TestFastBlockPanicGoesOnWithTheNext(t *testing.T) {
	f := newPanicFixture(t, "save", nil)
	f.setting(t, "fast", "http://127.0.0.1/good", DeliveryFast)
	f.svc.OfferBlock(7, []events.Event{events.NewLogEvent(&types.Log{BlockHash: common.Hash{7}, BlockNumber: 7})})
	f.requireOnePanicLog(t)
	assert.Equal(t, uint64(7), f.logs.All()[0].ContextMap()["block"])
	f.svc.OfferBlock(8, []events.Event{probeLog(8)})
	f.requireDelivered(t, 8)
}

// TestRetryRoundPanicRunsTheNext: a panic in a retry round is logged and the
// next round queues the pending notification.
func TestRetryRoundPanicRunsTheNext(t *testing.T) {
	f := newPanicFixture(t, "pending", nil)
	f.setting(t, "good", "http://127.0.0.1/good", DeliveryDurable)
	require.Eventually(t, func() bool { return f.store.calls.Load() > 1 }, 5*time.Second, time.Millisecond)
	f.requireOnePanicLog(t)
	require.NoError(t, f.store.Storage.SaveNotification(context.Background(), &Notification{
		ID: "pending", SettingID: "good", Type: NotificationTypeWebhook, Status: DeliveryStatusPending,
		Payload: &EventPayload{BlockNumber: 3},
	}))
	f.requireDelivered(t, 3)
}

// TestSettingsReloadPanicRunsTheNext: a panic while settings are reloaded is
// logged and they are reloaded again.
func TestSettingsReloadPanicRunsTheNext(t *testing.T) {
	old := settingsReload
	settingsReload = 5 * time.Millisecond
	t.Cleanup(func() { settingsReload = old }) // after the service stopped
	f := newPanicFixture(t, "reload", nil)
	require.Eventually(t, func() bool { return f.store.calls.Load() > 3 }, 5*time.Second, time.Millisecond)
	f.requireOnePanicLog(t)
}

// TestCleanupPanicRunsTheNext: a panic in a cleanup round is logged and the
// next round runs.
func TestCleanupPanicRunsTheNext(t *testing.T) {
	old := historyCleanup
	historyCleanup = 5 * time.Millisecond
	t.Cleanup(func() { historyCleanup = old })
	f := newPanicFixture(t, "cleanup", nil)
	require.Eventually(t, func() bool { return f.store.calls.Load() > 2 }, 5*time.Second, time.Millisecond)
	f.requireOnePanicLog(t)
}

// TestEventPanicGoesOnWithTheNext: a panic while handling an event of the bus
// is logged and the next event is handled.
func TestEventPanicGoesOnWithTheNext(t *testing.T) {
	bus := events.NewEventBus(64, 64)
	go bus.Run()
	t.Cleanup(bus.Stop)
	f := newPanicFixture(t, "save", func(s *NotificationService) { s.eventBus = bus })
	f.setting(t, "good", "http://127.0.0.1/good", DeliveryDurable)
	require.True(t, bus.Publish(probeLog(1)))
	f.requireOnePanicLog(t)
	require.True(t, bus.Publish(probeLog(2)))
	f.requireDelivered(t, 2)
}

// TestBatchPanicIsAnErrorOfTheBatch: a panic while a batch of the change
// stream is handled leaves the batch to be handled again.
func TestBatchPanicIsAnErrorOfTheBatch(t *testing.T) {
	old := consumeRetry
	consumeRetry = 5 * time.Millisecond
	t.Cleanup(func() { consumeRetry = old }) // after the service stopped
	stream := newStreamFixture(t)
	core, logs := observer.New(zap.ErrorLevel)
	store := &panicStore{Storage: stream.store, op: "save"}
	handler := &countingHandler{got: map[uint64]int{}}
	cfg := DefaultConfig()
	cfg.Enabled = true
	svc := NewService(cfg, store, nil, zap.New(core))
	svc.RegisterHandler(handler)
	require.NoError(t, svc.SetStream(stream.bus, ""))
	require.NoError(t, svc.Start(context.Background()))
	t.Cleanup(func() { stopService(t, svc) })
	stream.createSetting(t, svc)
	stream.commit(t, 1, 3)

	require.Eventually(t, func() bool { n, _ := handler.delivered(); return n == 3 }, 10*time.Second, 5*time.Millisecond)
	entries := logs.All()
	require.Len(t, entries, 1)
	assert.NotEmpty(t, entries[0].ContextMap()["stack"])
}
