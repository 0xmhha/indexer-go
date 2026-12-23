package stream

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// fakeOutbox is an outbox in memory whose reads tests can watch and hold.
type fakeOutbox struct {
	mu      sync.Mutex
	entries []port.OutboxEntry
	pruned  uint64 // sequences up to here are gone
	reads   int
	running int
	peak    int
	// onRead, when set, runs after a read took its snapshot and before it
	// returns.
	onRead func(ctx context.Context, n int, after uint64) error
	delay  time.Duration
	// onLast, when set, runs inside LastOutboxSeq.
	onLast func()
}

// commit appends n block events and returns the last sequence.
func (f *fakeOutbox) commit(t testing.TB, n int) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	for range n {
		seq := uint64(len(f.entries)) + 1
		data, err := events.MarshalEvent(&events.BlockEvent{Number: seq})
		require.NoError(t, err)
		f.entries = append(f.entries, port.OutboxEntry{Seq: seq, Type: string(events.EventTypeBlock), Data: data})
	}
	return uint64(len(f.entries))
}

func (f *fakeOutbox) ReadOutbox(ctx context.Context, after uint64, limit int) ([]port.OutboxEntry, error) {
	f.mu.Lock()
	f.reads++
	n := f.reads
	f.running++
	f.peak = max(f.peak, f.running)
	from := int(max(after, f.pruned))
	var out []port.OutboxEntry
	if from < len(f.entries) {
		out = append(out, f.entries[from:min(from+limit, len(f.entries))]...)
	}
	hook, delay := f.onRead, f.delay
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.running--
		f.mu.Unlock()
	}()
	time.Sleep(delay)
	if hook != nil {
		if err := hook(ctx, n, after); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (f *fakeOutbox) LastOutboxSeq(context.Context) (uint64, error) {
	f.mu.Lock()
	last, hook := uint64(len(f.entries)), f.onLast
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return last, nil
}

func (f *fakeOutbox) counts() (reads, peak int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads, f.peak
}

func newCatchUpEngine(t testing.TB, cfg EngineConfig, ob Outbox) *Engine {
	e := NewEngine(cfg)
	e.AddTopic("blocks", events.EventTypeBlock, numberEncoder(nil))
	e.SetOutbox(ob)
	t.Cleanup(e.Close)
	return e
}

// TestManyResumesReadTheOutboxWithinTheLimit: 500 subscriptions resuming at
// once run at most the limit of outbox reads at a time, share the reads of
// nearby positions, and each receives every sequence once.
func TestManyResumesReadTheOutboxWithinTheLimit(t *testing.T) {
	const clients, last = 500, 700
	ob := &fakeOutbox{delay: time.Millisecond}
	ob.commit(t, last)
	e := newCatchUpEngine(t, EngineConfig{}, ob)

	var wg sync.WaitGroup
	got := make([][]uint64, clients)
	for i := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := e.Connect()
			defer c.Close()
			from := uint64(i%5 + 1)
			if err := c.SubscribeFrom(context.Background(), "1", "blocks", Selector{}, from); err != nil {
				t.Error(err)
				return
			}
			got[i], _ = readUpTo(t, c, last)
		}()
	}
	wg.Wait()
	for i := range clients {
		requireRange(t, got[i], uint64(i%5+1), last)
	}
	reads, peak := ob.counts()
	require.LessOrEqual(t, peak, 2, "concurrent ReadOutbox calls")
	require.Less(t, reads, clients, "nearby positions share reads")
}

// holdRead makes read number n wait until release is closed, or its context
// ends; entered is closed when it starts waiting, cancelled when its context
// ended it.
func (f *fakeOutbox) holdRead(n int) (entered, release, cancelled chan struct{}) {
	entered, release, cancelled = make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.mu.Lock()
	defer f.mu.Unlock()
	f.onRead = func(ctx context.Context, got int, _ uint64) error {
		if got != n {
			return nil
		}
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			close(cancelled)
			return ctx.Err()
		}
	}
	return entered, release, cancelled
}

// publish gives the engine the events from..to of the fake outbox.
func (f *fakeOutbox) publish(t testing.TB, e *Engine, from, to uint64) {
	t.Helper()
	for seq := from; seq <= to; seq++ {
		ev := &events.BlockEvent{Number: seq}
		ev.SetSequence(seq)
		e.Publish(ev)
	}
}

// subscribeAsync runs SubscribeFrom in its own goroutine.
func subscribeAsync(ctx context.Context, c *Conn, id string, from uint64) <-chan error {
	done := make(chan error, 1)
	go func() { done <- c.SubscribeFrom(ctx, id, "blocks", Selector{}, from) }()
	return done
}

func requireResult(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("SubscribeFrom did not return")
		return nil
	}
}

// takeError reads frames until one carries an error.
func takeError(t *testing.T, c *Conn) (before []Frame, failed Frame) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		frames, err := c.Take()
		require.NoError(t, err, "only the subscription fails")
		for _, f := range frames {
			if f.Err != nil {
				return before, f
			}
			before = append(before, f)
		}
		select {
		case <-c.Ready():
		case <-deadline:
			t.Fatalf("no error frame after %d frames", len(before))
		}
	}
}

// TestLaterResumeDoesNotShareARunningRead: a read that already took its
// snapshot says nothing about events committed since, so a resume from them
// reads again instead of being refused as too old.
func TestLaterResumeDoesNotShareARunningRead(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 10)
	e := newCatchUpEngine(t, EngineConfig{}, ob)
	entered, release, _ := ob.holdRead(1)
	first := e.Connect()
	firstDone := subscribeAsync(context.Background(), first, "1", 11)
	<-entered
	ob.commit(t, 5)
	second := e.Connect()
	require.NoError(t, requireResult(t, subscribeAsync(context.Background(), second, "1", 11)))
	got, err := readUpTo(t, second, 15)
	require.NoError(t, err)
	requireRange(t, got, 11, 15)
	ob.publish(t, e, 11, 15)
	close(release)
	require.NoError(t, requireResult(t, firstDone), "committed after its read began, not pruned")
	got, err = readUpTo(t, first, 15)
	require.NoError(t, err)
	requireRange(t, got, 11, 15)
}

// TestCatchUpReadsAgainAfterAStaleRead: events committed and published while
// a catch-up's read runs are delivered once, from what the subscription holds
// or, when more were published than it holds, from another read.
func TestCatchUpReadsAgainAfterAStaleRead(t *testing.T) {
	for _, published := range []int{2, 20} {
		ob := &fakeOutbox{}
		ob.commit(t, 10)
		// 2 events wait in the subscription beside the queued stored ones; 20
		// are more than it holds.
		e := newCatchUpEngine(t, EngineConfig{Buffer: 8}, ob)
		entered, release, _ := ob.holdRead(1)
		c := e.Connect()
		done := subscribeAsync(context.Background(), c, "1", 1)
		<-entered // a read that sees 10 events
		last := ob.commit(t, published)
		ob.publish(t, e, 11, last)
		close(release)
		require.NoError(t, requireResult(t, done))
		got, err := readUpTo(t, c, last)
		require.NoError(t, err)
		requireRange(t, got, 1, last)
		reads, _ := ob.counts()
		require.LessOrEqual(t, reads, 3, "no busy loop")
	}
}

// TestCatchUpEndsWhenTheEventsAreGone: live events ahead of an outbox that no
// longer holds what is before them end the subscription, not the connection,
// instead of reading forever.
func TestCatchUpEndsWhenTheEventsAreGone(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 10)
	e := newCatchUpEngine(t, EngineConfig{}, ob)
	entered, release, _ := ob.holdRead(1)
	c := e.Connect()
	done := subscribeAsync(context.Background(), c, "1", 1)
	<-entered
	last := ob.commit(t, 3)
	ob.mu.Lock()
	ob.pruned = last
	ob.mu.Unlock()
	ob.publish(t, e, 12, 13)
	close(release)
	require.NoError(t, requireResult(t, done))
	before, failed := takeError(t, c)
	require.Len(t, before, 10)
	var tooOld *TooOldError
	require.ErrorAs(t, failed.Err, &tooOld)
	require.Equal(t, uint64(11), tooOld.From)
	require.Eventually(t, func() bool { return e.Stats().Subscriptions == 0 }, time.Second, time.Millisecond)
}

// TestPrunedDuringCatchUpFailsTheSubscription: the frames queued before the
// gap arrive first, then the error with the oldest sequence kept; another
// subscription of the connection goes on and the id is free again.
func TestPrunedDuringCatchUpFailsTheSubscription(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 600)
	e := newCatchUpEngine(t, EngineConfig{}, ob)
	c := e.Connect()
	require.NoError(t, c.Subscribe("live", "blocks", Selector{}, 0))
	entered, release, _ := ob.holdRead(2)
	require.NoError(t, c.SubscribeFrom(context.Background(), "1", "blocks", Selector{Tag: "mine"}, 1))
	<-entered
	ob.mu.Lock()
	ob.pruned = 550
	ob.onRead = nil
	ob.mu.Unlock()
	close(release)
	before, failed := takeError(t, c)
	require.Len(t, before, 512, "what was read before the gap")
	require.Equal(t, "mine", failed.Tag)
	var tooOld *TooOldError
	require.ErrorAs(t, failed.Err, &tooOld)
	require.Equal(t, uint64(551), tooOld.Oldest)

	ob.publish(t, e, 601, 601)
	require.Equal(t, []string{"live:601"}, payloads(takeAll(t, c, 1)))
	require.NoError(t, c.SubscribeFrom(context.Background(), "1", "blocks", Selector{}, 600))
}

// TestResumeThatWaitsTooLongIsRefused: waiting longer than the read wait for
// a turn fails that subscription alone, at its check or later.
func TestResumeThatWaitsTooLongIsRefused(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 600)
	e := newCatchUpEngine(t, EngineConfig{MaxCatchUpReads: 1, ReadWait: 50 * time.Millisecond}, ob)
	c := e.Connect()
	require.NoError(t, c.Subscribe("live", "blocks", Selector{}, 0))
	// The held read goes on after its waiter gave up, as a read that does not
	// watch its context does, so the slot stays taken.
	entered, release := make(chan struct{}), make(chan struct{})
	ob.onRead = func(_ context.Context, n int, _ uint64) error {
		if n == 2 {
			close(entered)
			<-release
		}
		return nil
	}
	require.NoError(t, c.SubscribeFrom(context.Background(), "1", "blocks", Selector{}, 1))
	<-entered

	require.NoError(t, c.SubscribeFrom(context.Background(), "2", "blocks", Selector{}, 1))
	refused := map[string]bool{}
	for len(refused) < 2 {
		frames, err := c.Take()
		require.NoError(t, err, "only the subscriptions fail")
		for _, f := range frames {
			if f.Err != nil {
				var busy *RetryLaterError
				require.ErrorAs(t, f.Err, &busy)
				require.Equal(t, DefaultRetryAfter, busy.After)
				refused[f.Sub] = true
			}
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	ob.publish(t, e, 601, 601)
	require.Equal(t, []string{"live:601"}, payloads(takeAll(t, c, 1)))
}

// TestSlowClientHoldsNoReadSlot: a catch-up waiting for its client to read
// does not delay another client's catch-up.
func TestSlowClientHoldsNoReadSlot(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 900)
	e := newCatchUpEngine(t, EngineConfig{Buffer: 8, MaxCatchUpReads: 1}, ob)
	slow := e.Connect()
	require.NoError(t, slow.SubscribeFrom(context.Background(), "1", "blocks", Selector{}, 1))
	other := e.Connect()
	require.NoError(t, other.SubscribeFrom(context.Background(), "1", "blocks", Selector{}, 1))
	got, err := readUpTo(t, other, 900)
	require.NoError(t, err)
	requireRange(t, got, 1, 900)
}

// TestSharedReadIsCancelledByItsLastWaiter: one caller leaving does not end
// the read the others wait for; the last one leaving does.
func TestSharedReadIsCancelledByItsLastWaiter(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 10)
	e := newCatchUpEngine(t, EngineConfig{MaxCatchUpReads: 1}, ob)
	// Hold the only slot with a read of another position, so the next two
	// resumes share a read that waits to start.
	blockEntered, unblock, _ := ob.holdRead(1)
	blocker := subscribeAsync(context.Background(), e.Connect(), "1", 1000)
	<-blockEntered
	src := e.outbox.Load()
	waiters := func() int {
		src.mu.Lock()
		defer src.mu.Unlock()
		if f := src.flights[0]; f != nil {
			return f.waiters
		}
		return 0
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	first := subscribeAsync(ctx1, e.Connect(), "1", 1)
	waiter := e.Connect()
	second := subscribeAsync(ctx2, waiter, "1", 2)
	require.Eventually(t, func() bool { return waiters() == 2 }, time.Second, time.Millisecond)
	require.NoError(t, requireResult(t, first))
	cancel1()
	require.Eventually(t, func() bool { return waiters() == 1 }, time.Second, time.Millisecond)
	close(unblock)
	require.NoError(t, requireResult(t, second))
	require.NoError(t, requireResult(t, blocker))
	readRange(t, waiter, 2, 10)

	// A running read whose only waiter leaves is cancelled.
	ob = &fakeOutbox{}
	ob.commit(t, 10)
	e = newCatchUpEngine(t, EngineConfig{MaxCatchUpReads: 1}, ob)
	entered, _, cancelled := ob.holdRead(1)
	ctx3, cancel3 := context.WithCancel(context.Background())
	last := subscribeAsync(ctx3, e.Connect(), "1", 1)
	require.NoError(t, requireResult(t, last))
	<-entered
	cancel3()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the read goes on without a waiter")
	}
}

// TestEndingASubscriptionEndsItsCatchUp: Unsubscribe, Close and a failed
// connection cancel the read a catch-up waits for.
func TestEndingASubscriptionEndsItsCatchUp(t *testing.T) {
	for name, end := range map[string]func(*Engine, *Conn){
		"unsubscribe": func(_ *Engine, c *Conn) { c.Unsubscribe("1") },
		"close":       func(_ *Engine, c *Conn) { c.Close() },
		"engine":      func(e *Engine, _ *Conn) { e.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			ob := &fakeOutbox{}
			ob.commit(t, 600)
			e := newCatchUpEngine(t, EngineConfig{}, ob)
			entered, _, cancelled := ob.holdRead(2)
			c := e.Connect()
			require.NoError(t, c.SubscribeFrom(context.Background(), "1", "blocks", Selector{}, 1))
			<-entered
			end(e, c)
			select {
			case <-cancelled:
			case <-time.After(5 * time.Second):
				t.Fatal("the catch-up goes on")
			}
		})
	}
}
