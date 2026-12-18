// Package lru provides a size-bounded cache that evicts the entry used
// least recently.
package lru

import (
	"container/list"
	"errors"
	"sync"
)

// ErrInvalidCapacity is returned by New for a capacity below 1.
var ErrInvalidCapacity = errors.New("lru: capacity must be positive")

// Cache maps keys to values and never holds more than its capacity.
// It is safe for concurrent use.
type Cache[K comparable, V any] struct {
	mu        sync.Mutex
	capacity  int
	order     *list.List // front = most recently used
	items     map[K]*list.Element
	evictions uint64
}

type entry[K comparable, V any] struct {
	key   K
	value V
}

// New returns an empty cache holding at most capacity entries.
func New[K comparable, V any](capacity int) (*Cache[K, V], error) {
	if capacity <= 0 {
		return nil, ErrInvalidCapacity
	}
	return &Cache[K, V]{capacity: capacity, order: list.New(), items: make(map[K]*list.Element, min(capacity, 1024))}, nil
}

// Get returns the value of k and marks it most recently used.
func (c *Cache[K, V]) Get(k K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*entry[K, V]).value, true
	}
	var zero V
	return zero, false
}

// Add stores v under k, replacing an existing value, and evicts the least
// recently used entry when the cache is over capacity.
func (c *Cache[K, V]) Add(k K, v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		el.Value.(*entry[K, V]).value = v
		c.order.MoveToFront(el)
		return
	}
	c.addLocked(k, v)
}

// addLocked inserts a new key and evicts over capacity; c.mu is held.
func (c *Cache[K, V]) addLocked(k K, v V) {
	c.items[k] = c.order.PushFront(&entry[K, V]{key: k, value: v})
	for c.order.Len() > c.capacity {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*entry[K, V]).key)
		c.evictions++
	}
}

// GetOrAdd returns the value of k when present, marking it most recently
// used. Otherwise it stores v, evicting like Add, and returns v. The check
// and the insert are one step, so concurrent callers get the same value.
func (c *Cache[K, V]) GetOrAdd(k K, v V) (actual V, loaded bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*entry[K, V]).value, true
	}
	c.addLocked(k, v)
	return v, false
}

// Len returns the number of entries.
func (c *Cache[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

// Evictions returns how many entries Add has removed for capacity.
func (c *Cache[K, V]) Evictions() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.evictions
}

// RemoveOldestWhile removes entries from the least recently used end while
// stale reports true for them, and returns how many it removed. stale runs
// with the cache locked and must not call the cache.
func (c *Cache[K, V]) RemoveOldestWhile(stale func(K, V) bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for el := c.order.Back(); el != nil; el = c.order.Back() {
		e := el.Value.(*entry[K, V])
		if !stale(e.key, e.value) {
			break
		}
		c.order.Remove(el)
		delete(c.items, e.key)
		removed++
	}
	return removed
}
