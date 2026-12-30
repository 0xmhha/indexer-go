package notifications

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// lockedKV is mockKVStore for concurrent use.
type lockedKV struct {
	mu sync.RWMutex
	kv *mockKVStore
}

func (l *lockedKV) Put(ctx context.Context, key, value []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kv.Put(ctx, key, value)
}

func (l *lockedKV) Get(ctx context.Context, key []byte) ([]byte, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.kv.Get(ctx, key)
}

func (l *lockedKV) Delete(ctx context.Context, key []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kv.Delete(ctx, key)
}

func (l *lockedKV) Iterate(ctx context.Context, prefix []byte, fn func(key, value []byte) bool) error {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.kv.Iterate(ctx, prefix, fn)
}

// funcHandler delivers with a function and counts the deliveries.
type funcHandler struct {
	countingHandler
	calls   atomic.Int32
	deliver func(*Notification) *DeliveryResult
}

func (h *funcHandler) Deliver(_ context.Context, n *Notification, _ *NotificationSetting) (*DeliveryResult, error) {
	h.calls.Add(1)
	return h.deliver(n), nil
}

// cancelAfterRead cancels a notification right after its first read, so the
// cancel arrives between the worker's read and its first write.
type cancelAfterRead struct {
	Storage
	once   sync.Once
	cancel func(id string)
}

func (s *cancelAfterRead) GetNotification(ctx context.Context, id string) (*Notification, error) {
	n, err := s.Storage.GetNotification(ctx, id)
	s.once.Do(func() { s.cancel(id) })
	return n, err
}

type cancelFixture struct {
	svc     *NotificationService
	store   Storage
	handler *funcHandler
}

func newCancelFixture(t *testing.T, deliver func(f *cancelFixture, n *Notification) *DeliveryResult) *cancelFixture {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Retry.MaxAttempts = 3
	cfg.DestinationRateLimit = 0
	f := &cancelFixture{store: NewPebbleStorage(&lockedKV{kv: newMockKVStore()})}
	f.svc = NewService(cfg, f.store, nil, zap.NewNop())
	f.svc.workCtx = context.Background()
	f.handler = &funcHandler{deliver: func(n *Notification) *DeliveryResult { return deliver(f, n) }}
	f.svc.RegisterHandler(f.handler)
	f.svc.settings["s"] = &NotificationSetting{ID: "s", Type: NotificationTypeWebhook, Enabled: true}
	return f
}

// queued stores a pending notification and returns the worker's copy of it.
func (f *cancelFixture) queued(t *testing.T, id string, retries int) *Notification {
	t.Helper()
	n := &Notification{
		ID: id, SettingID: "s", Type: NotificationTypeWebhook, Status: DeliveryStatusPending,
		RetryCount: retries, Payload: &EventPayload{}, CreatedAt: time.Now(),
	}
	require.NoError(t, f.store.SaveNotification(context.Background(), n))
	c := *n
	return &c
}

func (f *cancelFixture) cancel(t *testing.T, id string) {
	t.Helper()
	assert.NoError(t, f.svc.CancelNotification(context.Background(), id))
}

// requireCancelled checks that the notification is cancelled and is not due
// for another delivery.
func (f *cancelFixture) requireCancelled(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	got, err := f.store.GetNotification(ctx, id)
	require.NoError(t, err)
	require.Equal(t, DeliveryStatusCancelled, got.Status)
	pending, err := f.store.GetPendingNotifications(ctx, 10)
	require.NoError(t, err)
	require.Empty(t, pending)
	for _, st := range []DeliveryStatus{DeliveryStatusRetrying, DeliveryStatusFailed} {
		list, err := f.store.ListNotifications(ctx, &NotificationsFilter{Status: []DeliveryStatus{st}})
		require.NoError(t, err)
		require.Empty(t, list, st)
	}
}

func succeed(*cancelFixture, *Notification) *DeliveryResult { return &DeliveryResult{Success: true} }

func TestCancelledWhileQueuedIsNotDelivered(t *testing.T) {
	f := newCancelFixture(t, succeed)
	n := f.queued(t, "n", 0)
	f.cancel(t, n.ID)

	f.svc.processNotification(n)

	require.Zero(t, f.handler.calls.Load())
	f.requireCancelled(t, n.ID)
}

func TestCancelledBeforeTheSendingWriteIsNotDelivered(t *testing.T) {
	f := newCancelFixture(t, succeed)
	n := f.queued(t, "n", 0)
	f.svc.storage = &cancelAfterRead{Storage: f.store, cancel: func(id string) { f.cancel(t, id) }}

	f.svc.processNotification(n)

	require.Zero(t, f.handler.calls.Load())
	f.requireCancelled(t, n.ID)
}

func TestCancelledDuringAFailingDeliveryStaysCancelled(t *testing.T) {
	for name, retries := range map[string]int{"with retries left": 0, "on the last attempt": 2} {
		t.Run(name, func(t *testing.T) {
			f := newCancelFixture(t, func(f *cancelFixture, n *Notification) *DeliveryResult {
				f.cancel(t, n.ID)
				return &DeliveryResult{Error: "refused"}
			})
			n := f.queued(t, "n", retries)

			f.svc.processNotification(n)

			f.requireCancelled(t, n.ID)
			history, err := f.store.GetDeliveryHistory(context.Background(), n.ID)
			require.NoError(t, err)
			require.Len(t, history, 1)
			require.Equal(t, retries+1, history[0].Attempt)
			stats, err := f.store.GetStats(context.Background(), "s")
			require.NoError(t, err)
			require.Zero(t, stats.TotalFailed)
		})
	}
}

func TestCancelledDuringASuccessfulDeliveryIsSent(t *testing.T) {
	f := newCancelFixture(t, func(f *cancelFixture, n *Notification) *DeliveryResult {
		f.cancel(t, n.ID)
		return &DeliveryResult{Success: true}
	})
	n := f.queued(t, "n", 0)

	f.svc.processNotification(n)

	got, err := f.store.GetNotification(context.Background(), n.ID)
	require.NoError(t, err)
	require.Equal(t, DeliveryStatusSent, got.Status)
	stats, err := f.store.GetStats(context.Background(), "s")
	require.NoError(t, err)
	require.EqualValues(t, 1, stats.TotalSent)
}

func TestCancelledStaysCancelledWhenDeferredOrGivenUp(t *testing.T) {
	for name, write := range map[string]func(*NotificationService, *Notification){
		"deferred": func(s *NotificationService, n *Notification) { s.deferDelivery(n, time.Millisecond) },
		"given up": func(s *NotificationService, n *Notification) { s.giveUp(n, "no handler") },
	} {
		t.Run(name, func(t *testing.T) {
			f := newCancelFixture(t, succeed)
			n := f.queued(t, "n", 0)
			f.cancel(t, n.ID)

			write(f.svc, n)

			time.Sleep(2 * time.Millisecond) // past the deferral
			f.requireCancelled(t, n.ID)
		})
	}
}

// A retry by the owner queues the notification again; the queue may still
// hold the entry from before the cancel, which then is the only delivery.
func TestRetryOfACancelledNotification(t *testing.T) {
	f := newCancelFixture(t, succeed)
	n := f.queued(t, "n", 0)
	f.svc.running = true
	f.svc.enqueueNotification(n)
	f.cancel(t, n.ID)
	require.NoError(t, f.svc.RetryNotification(context.Background(), n.ID))
	require.Len(t, f.svc.queue, 1)

	f.svc.processNotification(<-f.svc.queue)

	require.EqualValues(t, 1, f.handler.calls.Load())
	got, err := f.store.GetNotification(context.Background(), n.ID)
	require.NoError(t, err)
	require.Equal(t, DeliveryStatusSent, got.Status)
}

// A cancel that runs beside a failing delivery, at whatever point, leaves
// the notification cancelled.
func TestCancelRacingAFailingDelivery(t *testing.T) {
	f := newCancelFixture(t, func(*cancelFixture, *Notification) *DeliveryResult {
		return &DeliveryResult{Error: "refused"}
	})
	n := f.queued(t, "n", 0)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		f.svc.processNotification(n)
	}()
	go func() {
		defer wg.Done()
		f.cancel(t, "n")
	}()
	wg.Wait()

	f.requireCancelled(t, "n")
}

// cancelBesideWrite starts a cancel as soon as a delivery writes a state it
// must not put over a cancel, and gives it time to land before the write.
type cancelBesideWrite struct {
	Storage
	cancel func()
	done   chan struct{}
	once   sync.Once
}

func (s *cancelBesideWrite) race(status DeliveryStatus) {
	if status != DeliveryStatusRetrying && status != DeliveryStatusFailed {
		return
	}
	s.once.Do(func() {
		go func() {
			defer close(s.done)
			s.cancel()
		}()
		select {
		case <-s.done:
		case <-time.After(50 * time.Millisecond):
		}
	})
}

func (s *cancelBesideWrite) UpdateNotification(ctx context.Context, n *Notification) error {
	s.race(n.Status)
	return s.Storage.UpdateNotification(ctx, n)
}

func (s *cancelBesideWrite) UpdateNotificationStatus(ctx context.Context, id string, status DeliveryStatus, message string) error {
	s.race(status)
	return s.Storage.UpdateNotificationStatus(ctx, id, status, message)
}

// A cancel that comes between a delivery's read of the stored state and its
// write waits for the write, which then does not replace the cancel.
func TestCancelBetweenTheReadAndTheWriteOfADelivery(t *testing.T) {
	refused := &DeliveryResult{Error: "refused"}
	for name, write := range map[string]func(*NotificationService, *Notification){
		"deferred": func(s *NotificationService, n *Notification) { s.deferDelivery(n, time.Hour) },
		"given up": func(s *NotificationService, n *Notification) { s.giveUp(n, "no handler") },
		"to retry": func(s *NotificationService, n *Notification) { s.handleDeliveryFailure(n, refused, nil) },
		"failed for good": func(s *NotificationService, n *Notification) {
			n.RetryCount = s.config.Retry.MaxAttempts - 1
			s.handleDeliveryFailure(n, refused, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCancelFixture(t, succeed)
			n := f.queued(t, "n", 0)
			racing := &cancelBesideWrite{Storage: f.store, done: make(chan struct{})}
			racing.cancel = func() { f.cancel(t, "n") }
			f.svc.storage = racing

			write(f.svc, n)

			<-racing.done
			f.requireCancelled(t, "n")
		})
	}
}
