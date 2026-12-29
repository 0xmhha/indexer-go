package stream

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/0xmhha/indexer-go/internal/recovered"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// The index narrows the subscriptions Publish tries to those that can match
// an event. A subscription names keys (Selector.Keys), a function of the
// event's type gives the keys of an event (Engine.SetKeys), and a
// subscription with keys is tried only for events sharing one of them.
// Subscriptions without keys are tried for every event of the type. Which
// of the tried ones receive the event is decided by Selector.Match alone.
//
// Lock order: Engine.pubMu, Engine.mu, typeIndex.mu. Conn.mu is taken with
// Engine.pubMu or Engine.mu held, never with typeIndex.mu.

// maxKeys is the most keys a subscription is indexed by. Removing one
// rebuilds the bucket of each of its keys, with changes and publishing of the
// type held up meanwhile. A subscription with more keys is tried for every
// event, like one without.
const maxKeys = 16

// Key is one value of an event that a subscription can ask for. Field says
// what Value is, so that equal bytes of different fields stay apart; both
// are the caller's to define.
type Key struct {
	Field int
	Value string
}

// KeyFunc returns every key of an event. It returns false for an event it
// does not know, and then every subscription of the type is tried.
type KeyFunc func(events.Event) ([]Key, bool)

// Selector selects the events of a subscription.
type Selector struct {
	// Keys narrows the events tried: an event Match accepts must have at
	// least one of them (by the type's KeyFunc). Empty, or more than
	// maxKeys: every event is tried.
	Keys []Key
	// Match returns true for the events to receive; nil receives all that
	// are tried.
	Match func(events.Event) bool
	// Tag is returned in the Err frame of a subscription that ended by
	// itself (SubscribeFrom).
	Tag any
}

// typeIndex holds one event type's subscriptions. Every slice in it is
// ordered by registration. Adding writes only past the end of the newest
// slice and removing makes a new one, so the elements of a slice never change
// and a publisher reads it after releasing mu.
type typeIndex struct {
	keys atomic.Pointer[KeyFunc]
	// keyPanics counts the panics of the key function. Publish alone uses it.
	keyPanics uint64
	// keyed counts the subscriptions in byKey, each once.
	keyed atomic.Int64

	mu    sync.RWMutex
	plain atomic.Pointer[[]*subscription] // without keys
	byKey map[Key][]*subscription         // never holds an empty slice
}

func newTypeIndex() *typeIndex {
	x := &typeIndex{byKey: make(map[Key][]*subscription)}
	x.plain.Store(new([]*subscription))
	return x
}

// add puts s into its buckets, or the list without keys.
func (x *typeIndex) add(s *subscription) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(s.keys) == 0 {
		next := append(*x.plain.Load(), s)
		x.plain.Store(&next)
		return
	}
	for _, k := range s.keys {
		x.byKey[k] = append(x.byKey[k], s)
	}
	x.keyed.Add(1)
}

// remove takes out subscriptions of x that the engine marked as removed
// (index == nil). It rebuilds only the slices that held one of them.
func (x *typeIndex) remove(subs []*subscription) {
	x.mu.Lock()
	defer x.mu.Unlock()
	removed := func(s *subscription) bool { return s.index == nil }
	plain := false
	touched := make(map[Key]struct{})
	for _, s := range subs {
		if len(s.keys) == 0 {
			plain = true
			continue
		}
		for _, k := range s.keys {
			touched[k] = struct{}{}
		}
		x.keyed.Add(-1)
	}
	if plain {
		next := slices.DeleteFunc(slices.Clone(*x.plain.Load()), removed)
		x.plain.Store(&next)
	}
	for k := range touched {
		next := slices.DeleteFunc(slices.Clone(x.byKey[k]), removed)
		if len(next) == 0 {
			delete(x.byKey, k)
			continue
		}
		x.byKey[k] = next
	}
}

// candidates returns the subscriptions to try for ev, each once, in the
// order they were registered. When the key function panics it returns that
// error as well, and every subscription.
func (x *typeIndex) candidates(ev events.Event) ([]*subscription, error) {
	var err error
	var keys []Key
	known := false
	if fn := x.keys.Load(); fn != nil && x.keyed.Load() > 0 {
		keys, known, err = tryKeys(*fn, ev)
	}

	var found [][]*subscription
	x.mu.RLock()
	if plain := *x.plain.Load(); len(plain) > 0 {
		found = append(found, plain)
	}
	if known {
		for _, k := range keys {
			if b := x.byKey[k]; b != nil {
				found = append(found, b)
			}
		}
	} else {
		for _, b := range x.byKey {
			found = append(found, b)
		}
	}
	x.mu.RUnlock()

	if len(found) == 0 {
		return nil, err
	}
	for len(found) > 1 { // merge pairs, so that many buckets stay cheap
		merged := found[:0]
		for pair := range slices.Chunk(found, 2) {
			if len(pair) == 2 {
				merged = append(merged, merge(pair[0], pair[1]))
			} else {
				merged = append(merged, pair[0])
			}
		}
		found = merged
	}
	return found[0], err
}

// tryKeys is fn with a panic as an error.
func tryKeys(fn KeyFunc, ev events.Event) (keys []Key, known bool, err error) {
	defer recovered.To(&err)
	keys, known = fn(ev)
	return keys, known, nil
}

// merge returns the subscriptions of two slices ordered by registration, in
// that order; one in both, under two of its keys, is there once.
func merge(a, b []*subscription) []*subscription {
	out := make([]*subscription, 0, len(a)+len(b))
	for len(a) > 0 && len(b) > 0 {
		switch {
		case a[0].order < b[0].order:
			out, a = append(out, a[0]), a[1:]
		case a[0].order > b[0].order:
			out, b = append(out, b[0]), b[1:]
		default:
			out, a, b = append(out, a[0]), a[1:], b[1:]
		}
	}
	return append(append(out, a...), b...)
}

// SetKeys sets the key function of an event type's subscriptions. Set it
// before subscribing: a subscription registered without one is tried for
// every event.
func (e *Engine) SetKeys(eventType events.EventType, keys KeyFunc) {
	e.mu.Lock()
	defer e.mu.Unlock()
	x := e.typeIndexLocked(eventType)
	if keys == nil {
		x.keys.Store(nil)
		return
	}
	x.keys.Store(&keys)
}

// typeIndexLocked returns the index of an event type, adding it if needed.
// e.mu is held.
func (e *Engine) typeIndexLocked(eventType events.EventType) *typeIndex {
	idx := *e.index.Load()
	if x := idx[eventType]; x != nil {
		return x
	}
	next := make(map[events.EventType]*typeIndex, len(idx)+1)
	for k, v := range idx {
		next[k] = v
	}
	x := newTypeIndex()
	next[eventType] = x
	e.index.Store(&next)
	return x
}

// register puts s into the index unless it was unsubscribed, or its
// connection ended, since it was created.
func (e *Engine) register(s *subscription, t topic) {
	e.mu.Lock()
	defer e.mu.Unlock()
	c := s.conn
	c.mu.Lock()
	current := c.err == nil && c.subs[s.id] == s
	c.mu.Unlock()
	if !current {
		return
	}
	x := e.typeIndexLocked(t.eventType)
	if x.keys.Load() == nil {
		s.keys = nil
	}
	e.lastOrder++
	s.order, s.index = e.lastOrder, x
	x.add(s)
	e.subscriptions.Add(1)
}

// unregister takes subscriptions out of the index; those not in it are
// ignored.
func (e *Engine) unregister(subs ...*subscription) {
	e.mu.Lock()
	defer e.mu.Unlock()
	removed := make(map[*typeIndex][]*subscription)
	for _, s := range subs {
		if s.index != nil {
			removed[s.index] = append(removed[s.index], s)
			s.index = nil
		}
	}
	for x, gone := range removed {
		x.remove(gone)
		e.subscriptions.Add(-int64(len(gone)))
	}
}

// indexKeys returns a copy of keys without repeats, or nil when they are more
// than maxKeys.
func indexKeys(keys []Key) []Key {
	if len(keys) == 0 {
		return nil
	}
	seen := make(map[Key]struct{}, min(len(keys), maxKeys))
	out := make([]Key, 0, min(len(keys), maxKeys))
	for _, k := range keys {
		if _, ok := seen[k]; !ok {
			if len(out) == maxKeys {
				return nil
			}
			seen[k] = struct{}{}
			out = append(out, k)
		}
	}
	return out
}
