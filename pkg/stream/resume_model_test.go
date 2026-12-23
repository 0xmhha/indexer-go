package stream

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// modelOutbox is an outbox that answers after a random delay and can be
// pruned while it is read.
type modelOutbox struct {
	mu     sync.Mutex
	es     []port.OutboxEntry
	pruned uint64
}

func (o *modelOutbox) ReadOutbox(ctx context.Context, after uint64, limit int) ([]port.OutboxEntry, error) {
	o.mu.Lock()
	from := int(max(after, o.pruned))
	var out []port.OutboxEntry
	if from < len(o.es) {
		out = append(out, o.es[from:min(from+limit, len(o.es))]...)
	}
	o.mu.Unlock()
	if d := rand.IntN(4); d > 0 {
		select {
		case <-time.After(time.Duration(rand.IntN(d*300)) * time.Microsecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return out, nil
}
func (o *modelOutbox) LastOutboxSeq(context.Context) (uint64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return uint64(len(o.es)), nil
}
func modelEvent(seq uint64) events.Event {
	ev := &events.BlockEvent{Number: seq}
	ev.SetSequence(seq)
	return ev
}
func (o *modelOutbox) commit(t testing.TB, n int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for range n {
		seq := uint64(len(o.es)) + 1
		ty := events.EventTypeBlock
		if seq%7 == 3 || seq%11 == 5 {
			ty = events.EventTypeReorg
		}
		var ev events.Event = &events.BlockEvent{Number: seq}
		if ty == events.EventTypeReorg {
			ev = &events.ReorgEvent{}
		}
		data, err := events.MarshalEvent(ev)
		if err != nil {
			t.Error(err)
		}
		o.es = append(o.es, port.OutboxEntry{Seq: seq, Type: string(ty), Data: data})
	}
}
func (o *modelOutbox) last() uint64     { v, _ := o.LastOutboxSeq(context.Background()); return v }
func (o *modelOutbox) prunedTo() uint64 { o.mu.Lock(); defer o.mu.Unlock(); return o.pruned }

type msub struct {
	id, topic string
	mod       uint64
	next      uint64 // lowest sequence not yet accounted for; 0: live, nothing received
	resume    bool
}

func (s *msub) matches(o *modelOutbox, seq uint64) bool {
	o.mu.Lock()
	ty := events.EventType(o.es[seq-1].Type)
	o.mu.Unlock()
	want := events.EventTypeBlock
	if s.topic == "reorgs" {
		want = events.EventTypeReorg
	}
	return ty == want && seq%s.mod == 0
}

// stats collects the broken promises of a run, each with one example.
type stats struct {
	mu       sync.Mutex
	c        map[string]int
	examples map[string]string
}

func (s *stats) add(k, ex string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.c[k]++
	if _, ok := s.examples[k]; !ok {
		s.examples[k] = ex
	}
}

// modelRound runs clients that resume, read slowly, leave and reconnect
// against a relay that lags the commits, and records in st every gap,
// repetition, unfounded SEQUENCE_TOO_OLD, resumeFrom that would skip an event
// and stalled client.
func modelRound(t *testing.T, seed uint64, st *stats) {
	r := rand.New(rand.NewPCG(seed, 1))
	buffer := []int{8, 64, 512, 4096}[r.IntN(4)]
	reads := 1 + r.IntN(3)
	o := &modelOutbox{}
	o.commit(t, 1+r.IntN(1500))
	e := NewEngine(EngineConfig{Buffer: buffer, MaxCatchUpReads: reads, ReadWait: 3 * time.Second})
	e.AddTopic("blocks", events.EventTypeBlock, func(ev events.Event) ([]byte, bool) { return []byte("x"), true })
	e.AddTopic("reorgs", events.EventTypeReorg, func(ev events.Event) ([]byte, bool) { return []byte("x"), true })
	e.SetOutbox(o)
	var published atomic.Uint64
	ctx, stop := context.WithCancel(context.Background())
	var bg, cl sync.WaitGroup
	var quiet atomic.Bool
	prune := r.IntN(2) == 0
	commitN, lagMax := 1+r.IntN(40), 1+r.IntN(300)
	// relay, lagging behind commits
	start := o.last() - uint64(min(int(o.last()), r.IntN(400)))
	published.Store(start)
	bg.Add(3)
	go func() {
		defer bg.Done()
		for ctx.Err() == nil {
			last := o.last()
			for s := published.Load() + 1; s <= last; s++ {
				o.mu.Lock()
				ty := o.es[s-1].Type
				o.mu.Unlock()
				var ev events.Event
				if events.EventType(ty) == events.EventTypeReorg {
					x := &events.ReorgEvent{}
					x.SetSequence(s)
					ev = x
				} else {
					ev = modelEvent(s)
				}
				e.Publish(ev)
				published.Store(s)
				if rand.IntN(lagMax) == 0 {
					time.Sleep(time.Duration(rand.IntN(2000)) * time.Microsecond)
				}
			}
			time.Sleep(50 * time.Microsecond)
		}
	}()
	go func() {
		defer bg.Done()
		for i := 0; i < 150 && ctx.Err() == nil; i++ {
			o.commit(t, rand.IntN(commitN)+1)
			time.Sleep(time.Duration(rand.IntN(1500)) * time.Microsecond)
		}
		quiet.Store(true)
	}()
	go func() {
		defer bg.Done()
		for prune && ctx.Err() == nil && !quiet.Load() {
			time.Sleep(time.Duration(rand.IntN(20)) * time.Millisecond)
			p := published.Load()
			keep := uint64(rand.IntN(1000))
			o.mu.Lock()
			if p > keep && p-keep > o.pruned {
				o.pruned = p - keep
			}
			o.mu.Unlock()
		}
	}()
	var ids atomic.Int64
	nclients := 1 + r.IntN(8)
	for ci := range nclients {
		cr := rand.New(rand.NewPCG(seed, uint64(ci)+100))
		cl.Add(1)
		go func() {
			defer cl.Done()
			var subs []*msub
			for range 1 + cr.IntN(3) {
				s := &msub{topic: "blocks", mod: 1}
				if cr.IntN(3) == 0 {
					s.topic = "reorgs"
				}
				if cr.IntN(3) == 0 {
					s.mod = uint64(2 + cr.IntN(50))
				}
				if cr.IntN(4) != 0 {
					s.resume = true
					p := o.prunedTo()
					s.next = p + 1 + uint64(cr.IntN(int(o.last()-p)+20))
				}
				subs = append(subs, s)
			}
			slowness := cr.IntN(4)
			deadline := time.Now().Add(20 * time.Second)
			for conns := 0; conns < 200; conns++ {
				c := e.Connect()
				live := map[string]*msub{}
				for _, s := range subs {
					s.id = strconv.FormatInt(ids.Add(1), 10)
					mod := s.mod
					sel := Selector{Match: func(ev events.Event) bool { return events.SequenceOf(ev)%mod == 0 }}
					var err error
					if s.resume || s.next > 0 {
						err = c.SubscribeFrom(context.Background(), s.id, s.topic, sel, max(1, s.next))
					} else {
						err = c.Subscribe(s.id, s.topic, sel, 0)
					}
					var tooOld *TooOldError
					var busy *RetryLaterError
					switch {
					case err == nil:
						live[s.id] = s
					case errors.As(err, &tooOld):
						if o.prunedTo() < tooOld.From {
							st.add("SPURIOUS_TOO_OLD", fmt.Sprintf("seed=%d buf=%d %v pruned=%d", seed, buffer, err, o.prunedTo()))
						}
						st.add("sync_too_old", "")
					case errors.As(err, new(*SlowError)):
						// An earlier subscription overflowed the connection already.
						st.add("subscribe_after_disconnect", "")
					case errors.As(err, &busy):
						st.add("retry_later", "")
					default:
						st.add("subscribe_err", fmt.Sprint(err))
					}
				}
				dropped := map[*msub]bool{}
				for {
					frames, err := c.Take()
					if err != nil {
						var slow *SlowError
						if errors.As(err, &slow) {
							st.add("slow", "")
							for _, s := range live {
								if slow.ResumeFrom == 0 || s.next == 0 {
									continue
								}
								// matching events in [s.next, ResumeFrom) would be skipped
								for q := s.next; q < slow.ResumeFrom && q <= o.last(); q++ {
									if s.matches(o, q) {
										st.add("RESUMEFROM_SKIPS", fmt.Sprintf("seed=%d buf=%d sub next=%d resumeFrom=%d resume=%v", seed, buffer, s.next, slow.ResumeFrom, s.resume))
										break
									}
								}
							}
						} else if errors.Is(err, ErrConnClosed) && e.Closed() {
							c.Close()
							return // the engine stopped
						} else {
							st.add("CONN_ERR", fmt.Sprintf("seed=%d %v", seed, err))
						}
						break
					}
					for _, f := range frames {
						s := live[f.Sub]
						if s == nil {
							st.add("FRAME_AFTER_END", fmt.Sprintf("seed=%d", seed))
							continue
						}
						if f.Err != nil {
							var tooOld *TooOldError
							if errors.As(f.Err, &tooOld) {
								st.add("async_too_old", "")
								if o.prunedTo() < tooOld.From {
									st.add("SPURIOUS_TOO_OLD", fmt.Sprintf("seed=%d buf=%d %v pruned=%d last=%d subnext=%d", seed, buffer, f.Err, o.prunedTo(), o.last(), s.next))
								}
							} else {
								st.add("async_retry", "")
							}
							delete(live, f.Sub)
							if tooOld != nil {
								s.next, s.resume = o.prunedTo()+1, true
							}
							continue
						}
						if s.next != 0 {
							for q := s.next; q < f.Seq; q++ {
								if s.matches(o, q) {
									st.add("GAP", fmt.Sprintf("seed=%d buf=%d reads=%d want %d got %d resume=%v", seed, buffer, reads, q, f.Seq, s.resume))
									break
								}
							}
							if f.Seq < s.next {
								st.add("DUP_OR_REORDER", fmt.Sprintf("seed=%d buf=%d next %d got %d", seed, buffer, s.next, f.Seq))
							}
						}
						s.next = f.Seq + 1
						st.add("frames", "")
					}
					if len(live) > 0 && cr.IntN(200) == 0 {
						for id, s := range live {
							c.Unsubscribe(id)
							delete(live, id)
							dropped[s] = true
							break
						}
					}
					if cr.IntN(500) == 0 {
						st.add("client_reconnect", "")
						break
					}
					if slowness > 0 && cr.IntN(10) < slowness {
						time.Sleep(time.Duration(cr.IntN(slowness*2000)) * time.Microsecond)
					}
					done := quiet.Load() && published.Load() == o.last()
					if done {
						behind := false
						for _, s := range live {
							from := s.next
							if from == 0 {
								continue
							}
							for q := from; q <= o.last(); q++ {
								if s.matches(o, q) {
									behind = true
									break
								}
							}
						}
						if !behind {
							c.Close()
							return
						}
					}
					if time.Now().After(deadline) {
						var d string
						for _, s := range live {
							d += fmt.Sprintf("[%s next=%d mod=%d]", s.topic, s.next, s.mod)
						}
						st.add("STALL", fmt.Sprintf("seed=%d buf=%d last=%d %s", seed, buffer, o.last(), d))
						c.Close()
						return
					}
					select {
					case <-c.Ready():
					case <-c.Done():
					case <-time.After(2 * time.Millisecond):
					}
				}
				c.Close()
				var keep []*msub
				for _, s := range subs {
					if !dropped[s] {
						keep = append(keep, s)
					}
				}
				subs = keep
				if len(subs) == 0 {
					return
				}
			}
			st.add("gave_up_after_200_connections", fmt.Sprintf("seed=%d buf=%d", seed, buffer))
		}()
	}
	if r.IntN(8) == 0 { // engine stops while clients run
		time.Sleep(time.Duration(r.IntN(50)) * time.Millisecond)
		st.add("engine_stops", "")
		e.Close()
		// clients see closed connections until they give up
		cl.Wait()
	}
	cl.Wait()
	stop()
	bg.Wait()
	e.Close()
}

// modelRounds keeps the model short; raise it to search longer.
const modelRounds = 6

// TestResumeModel checks the promises of resuming subscriptions over random
// schedules: every matching sequence once and in order, SEQUENCE_TOO_OLD only
// for pruned events, and a resumeFrom that skips nothing.
func TestResumeModel(t *testing.T) {
	st := &stats{c: map[string]int{}, examples: map[string]string{}}
	for seed := uint64(1); seed <= modelRounds; seed++ {
		modelRound(t, seed, st)
	}
	require.Positive(t, st.c["frames"], "the model delivered nothing")
	for _, broken := range []string{"GAP", "DUP_OR_REORDER", "FRAME_AFTER_END", "CONN_ERR", "STALL",
		"SPURIOUS_TOO_OLD", "RESUMEFROM_SKIPS", "subscribe_err", "gave_up_after_200_connections"} {
		require.Zerof(t, st.c[broken], "%s: %s", broken, st.examples[broken])
	}
}
