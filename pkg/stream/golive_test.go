package stream

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/events"
)

// readRange reads c until it holds up to to, requiring every sequence from
// from once and in order.
func readRange(t *testing.T, c *Conn, from, to uint64) {
	t.Helper()
	got, err := readUpTo(t, c, to)
	require.NoError(t, err, "got %v", got)
	requireRange(t, got, from, to)
}

// heldResume starts a resume from 1 on an outbox of stored events whose first
// read is held until the returned release channel is closed.
func heldResume(t *testing.T, buffer, stored int) (*fakeOutbox, *Engine, *Conn, chan struct{}) {
	t.Helper()
	ob := &fakeOutbox{}
	ob.commit(t, stored)
	e := newCatchUpEngine(t, EngineConfig{Buffer: buffer}, ob)
	entered, release, _ := ob.holdRead(1)
	c := e.Connect()
	done := subscribeAsync(context.Background(), c, "1", 1)
	<-entered
	require.NoError(t, requireResult(t, done))
	return ob, e, c, release
}

// TestEventsHeldDuringCatchUpDoNotDisconnectALateReader: more events arrived
// during a read than the queue has room for, and the client reads a little
// late: they wait for room instead of failing the connection.
func TestEventsHeldDuringCatchUpDoNotDisconnectALateReader(t *testing.T) {
	ob, e, c, release := heldResume(t, 8, 3)
	last := ob.commit(t, 8)
	ob.publish(t, e, 4, last)
	close(release)
	time.Sleep(100 * time.Millisecond)
	// What waits leaves room for live events, whatever was held.
	require.LessOrEqual(t, queued(c, "1"), 8/2+1)
	readRange(t, c, 1, last)

	ob.publish(t, e, last+1, ob.commit(t, 1))
	readRange(t, c, last+1, last+1)
}

// TestEventsDroppedDuringCatchUpAreReadAgain: the event that overflows the
// held events leaves none held; the subscription must still read them.
func TestEventsDroppedDuringCatchUpAreReadAgain(t *testing.T) {
	ob, e, c, release := heldResume(t, 8, 3)
	last := ob.commit(t, 9) // one more than the held events may be
	ob.publish(t, e, 4, last)
	close(release)
	readRange(t, c, 1, last)
}

// TestLaggingRelayDoesNotMakeEventsTooOld: events the read already returned
// are published during it and overflow the held events; the empty read that
// could follow does not mean they were pruned.
func TestLaggingRelayDoesNotMakeEventsTooOld(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 100)
	e := newCatchUpEngine(t, EngineConfig{Buffer: 8}, ob)
	entered, release, _ := ob.holdRead(1)
	c := e.Connect()
	done := subscribeAsync(context.Background(), c, "1", 90)
	<-entered
	ob.publish(t, e, 90, 100)
	close(release)
	require.NoError(t, requireResult(t, done))
	readRange(t, c, 90, 100)
	ob.publish(t, e, 101, ob.commit(t, 1))
	readRange(t, c, 101, 101)
}

// TestResumeFromCoversASubscriptionStillReading: a live subscription
// overflows the queue while another has read nothing yet.
func TestResumeFromCoversASubscriptionStillReading(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 10)
	e := newCatchUpEngine(t, EngineConfig{Buffer: 8}, ob)
	entered, release, _ := ob.holdRead(1)
	defer close(release)
	c := e.Connect()
	require.NoError(t, c.Subscribe("live", "blocks", Selector{}, 0))
	done := subscribeAsync(context.Background(), c, "behind", 3)
	<-entered
	require.NoError(t, requireResult(t, done))
	ob.publish(t, e, 11, ob.commit(t, 9))
	requireResumeFrom(t, c, 3)
}

// TestResumeFromCoversOlderFramesQueuedLater: frames read from the outbox
// follow newer live ones in the queue.
func TestResumeFromCoversOlderFramesQueuedLater(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 10)
	e := newCatchUpEngine(t, EngineConfig{Buffer: 8}, ob)
	c := e.Connect()
	require.NoError(t, c.Subscribe("live", "blocks", Selector{}, 0))
	ob.publish(t, e, 11, ob.commit(t, 3))
	old := func(ev events.Event) bool { return events.SequenceOf(ev) == 10 }
	require.NoError(t, c.SubscribeFrom(context.Background(), "old", "blocks", Selector{Match: old}, 10))
	require.Eventually(t, func() bool { return queued(c, "old") == 1 && !catching(c, "old") },
		5*time.Second, time.Millisecond)
	ob.publish(t, e, 14, ob.commit(t, 6))
	requireResumeFrom(t, c, 10)
}

func requireResumeFrom(t *testing.T, c *Conn, want uint64) {
	t.Helper()
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the connection was not disconnected")
	}
	_, err := c.Take()
	var slow *SlowError
	require.ErrorAs(t, err, &slow)
	require.Equal(t, want, slow.ResumeFrom)
}

func queued(c *Conn, id string) (n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range c.queue {
		if f.Sub == id {
			n++
		}
	}
	return n
}

func catching(c *Conn, id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.subs[id]
	return s != nil && s.catching
}

// TestSubscribeFromDoesNotWaitForTheOutbox: the caller reads the client's
// messages, so it must not wait for a turn to read or for the read.
func TestSubscribeFromDoesNotWaitForTheOutbox(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	e := newCatchUpEngine(t, EngineConfig{}, ob)
	_, release, _ := ob.holdRead(1)
	c := e.Connect()
	done := subscribeAsync(context.Background(), c, "1", 1)
	require.NoError(t, requireResult(t, done))
	close(release)
	readRange(t, c, 1, 3)
}

// TestReusedIDDoesNotGetFramesOfTheFormerSubscription.
func TestReusedIDDoesNotGetFramesOfTheFormerSubscription(t *testing.T) {
	e := newCatchUpEngine(t, EngineConfig{}, &fakeOutbox{})
	c := e.Connect()
	require.NoError(t, c.Subscribe("1", "blocks", Selector{}, 0))
	e.Publish(&events.BlockEvent{Number: 1})
	c.Unsubscribe("1")
	require.NoError(t, c.Subscribe("1", "blocks", Selector{}, 0))
	frames, err := c.Take()
	require.NoError(t, err)
	require.Empty(t, frames)
}

// TestLastSequenceReadCountsAgainstTheReadLimit.
func TestLastSequenceReadCountsAgainstTheReadLimit(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 10)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	ob.onLast = func() {
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	e := newCatchUpEngine(t, EngineConfig{MaxCatchUpReads: 1}, ob)
	c := e.Connect()
	require.NoError(t, c.SubscribeFrom(context.Background(), "ahead", "blocks", Selector{}, 100))
	<-entered
	require.NoError(t, c.SubscribeFrom(context.Background(), "behind", "blocks", Selector{}, 1))
	time.Sleep(50 * time.Millisecond)
	reads, _ := ob.counts()
	require.Equal(t, 1, reads, "no read runs beside the read of the last sequence")
	close(release)
	readRange(t, c, 1, 10)
}

// TestEndedSubscriptionTakesNoLiveEvent: a publisher may still hold a
// subscription that ended by itself.
func TestEndedSubscriptionTakesNoLiveEvent(t *testing.T) {
	e := newCatchUpEngine(t, EngineConfig{}, &fakeOutbox{})
	c := e.Connect()
	require.NoError(t, c.Subscribe("1", "blocks", Selector{}, 0))
	c.mu.Lock()
	s := c.subs["1"]
	c.mu.Unlock()
	c.failSubscription(s, &RetryLaterError{})
	require.False(t, c.deliver(s, Frame{Sub: "1", Seq: 1}))
	require.Equal(t, 1, queued(c, "1"), "only the error frame")
}

// selecting is a selector of the sequences from from.
func selecting(from uint64) Selector {
	return Selector{Match: func(ev events.Event) bool { return events.SequenceOf(ev) >= from }}
}

func requireLive(t *testing.T, c *Conn, id string) {
	t.Helper()
	require.Eventually(t, func() bool { return !catching(c, id) }, 5*time.Second, time.Millisecond)
}

// TestResumeFromCoversASubscriptionThatEnded: the connection overflows before
// the client was told that another subscription ended by itself. Resuming
// from that one's position tells it again; a later position would skip the
// events the outbox still keeps.
func TestResumeFromCoversASubscriptionThatEnded(t *testing.T) {
	for name, end := range map[string]func(*fakeOutbox){
		"too old": func(ob *fakeOutbox) { ob.pruned = 5 },
		"retry later": func(ob *fakeOutbox) {
			ob.onRead = func(context.Context, int, uint64) error { return &RetryLaterError{} }
		},
	} {
		t.Run(name, func(t *testing.T) {
			ob := &fakeOutbox{}
			ob.commit(t, 20)
			e := newCatchUpEngine(t, EngineConfig{Buffer: 8}, ob)
			c := e.Connect()
			end(ob)
			require.NoError(t, c.Subscribe("live", "blocks", Selector{}, 0))
			require.NoError(t, c.SubscribeFrom(context.Background(), "old", "blocks", Selector{}, 2))
			require.Eventually(t, func() bool { return queued(c, "old") == 1 }, 5*time.Second, time.Millisecond)
			ob.publish(t, e, 21, ob.commit(t, 9))
			requireResumeFrom(t, c, 2)
		})
	}
}

// TestOnlyTheNextEventDroppedIsReadAgain: the read returned every event but
// the last of those that overflowed the held ones.
func TestOnlyTheNextEventDroppedIsReadAgain(t *testing.T) {
	ob, e, c, release := heldResume(t, 8, 11)
	ob.commit(t, 1)
	ob.publish(t, e, 4, 12) // 8 are held, the ninth overflows
	close(release)
	readRange(t, c, 1, 12)
}

// TestFullReadAfterMissingEventsIsNotTooOld: the read that finds the missing
// events is full and the one after it is empty: nothing was pruned.
func TestFullReadAfterMissingEventsIsNotTooOld(t *testing.T) {
	ob, e, c, release := heldResume(t, 8, 3)
	last := ob.commit(t, resumeBatch-3) // reads start at multiples of resumeBatch
	ob.publish(t, e, 4, 12)
	close(release)
	readRange(t, c, 1, last)
	requireLive(t, c, "1")
}

// TestHeldEventsLeaveRoomBesideOtherSubscriptions: going live counts what
// other subscriptions have queued.
func TestHeldEventsLeaveRoomBesideOtherSubscriptions(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	e := newCatchUpEngine(t, EngineConfig{Buffer: 8}, ob)
	entered, release, _ := ob.holdRead(1)
	c := e.Connect()
	require.NoError(t, c.Subscribe("live", "blocks", Selector{}, 0))
	require.NoError(t, c.SubscribeFrom(context.Background(), "1", "blocks", selecting(4), 1))
	<-entered
	ob.publish(t, e, 4, ob.commit(t, 4)) // 4 queued for live, 4 held
	close(release)
	require.Eventually(t, func() bool { return queued(c, "1") > 0 }, 5*time.Second, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	require.Equal(t, 1, queued(c, "1"), "half the queue is for live events")
	require.Equal(t, 4, queued(c, "live"))
}

// TestNothingHeldGoesLiveWithoutRoom: a catch-up that has nothing to queue
// does not depend on the room others leave.
func TestNothingHeldGoesLiveWithoutRoom(t *testing.T) {
	ob := &fakeOutbox{}
	ob.commit(t, 3)
	e := newCatchUpEngine(t, EngineConfig{Buffer: 8}, ob)
	entered, release, _ := ob.holdRead(1)
	c := e.Connect()
	require.NoError(t, c.Subscribe("live", "blocks", Selector{}, 0))
	require.NoError(t, c.SubscribeFrom(context.Background(), "1", "blocks", selecting(100), 1))
	<-entered
	ob.publish(t, e, 4, ob.commit(t, 6))
	close(release)
	requireLive(t, c, "1")
	require.Zero(t, queued(c, "1"), "no error frame")
}

// TestWaitingForRoomEndsWithItsContext: completing a subscription ends its
// wait for room although the client reads nothing.
func TestWaitingForRoomEndsWithItsContext(t *testing.T) {
	e := newCatchUpEngine(t, EngineConfig{Buffer: 1}, &fakeOutbox{})
	c := e.Connect()
	require.NoError(t, c.Subscribe("1", "blocks", Selector{}, 0))
	e.Publish(&events.BlockEvent{Number: 1})
	c.mu.Lock()
	s := c.subs["1"]
	c.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- c.backfill(ctx, s, Frame{Sub: "1", Seq: 2}) }()
	cancel()
	select {
	case queued := <-done:
		require.False(t, queued)
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for room")
	}
}
