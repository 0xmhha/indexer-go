package lru

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewRejectsNonPositiveCapacity(t *testing.T) {
	for _, n := range []int{0, -1} {
		_, err := New[int, int](n)
		require.ErrorIs(t, err, ErrInvalidCapacity)
	}
}

func TestCacheEvictsLeastRecentlyUsed(t *testing.T) {
	c, err := New[string, int](2)
	require.NoError(t, err)
	c.Add("a", 1)
	c.Add("b", 2)
	_, _ = c.Get("a") // b is now the oldest
	c.Add("c", 3)
	_, okB := c.Get("b")
	require.False(t, okB)
	v, okA := c.Get("a")
	require.True(t, okA)
	require.Equal(t, 1, v)
	require.Equal(t, uint64(1), c.Evictions())
}

func TestCacheAddReplacesValue(t *testing.T) {
	c, _ := New[string, int](2)
	c.Add("a", 1)
	c.Add("a", 2)
	v, _ := c.Get("a")
	require.Equal(t, 2, v)
	require.Equal(t, 1, c.Len())
}

func TestCacheNeverExceedsCapacity(t *testing.T) {
	c, _ := New[int, int](10)
	for i := 0; i < 1000; i++ {
		c.Add(i, i)
		require.LessOrEqual(t, c.Len(), 10)
	}
	require.Equal(t, uint64(990), c.Evictions())
}

func TestCacheConcurrentAccess(t *testing.T) {
	c, _ := New[int, int](64)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				c.Add((g*31+i)%200, i)
				c.Get(i % 200)
			}
		}()
	}
	wg.Wait()
	require.LessOrEqual(t, c.Len(), 64)
}

func TestCacheRemoveOldestWhile(t *testing.T) {
	c, _ := New[int, int](10)
	for i := 1; i <= 5; i++ {
		c.Add(i, i)
	}
	_, _ = c.Get(1) // order, oldest first: 2 3 4 5 1
	removed := c.RemoveOldestWhile(func(_ int, v int) bool { return v < 4 })
	require.Equal(t, 2, removed) // 2 and 3; 4 stops the walk
	require.Equal(t, 3, c.Len())
	_, ok := c.Get(1)
	require.True(t, ok, "an entry behind a fresh one is kept")
	require.Equal(t, uint64(0), c.Evictions(), "removing stale entries is not a capacity eviction")
}

func TestCacheGetOrAddKeepsFirstValue(t *testing.T) {
	c, _ := New[string, int](2)
	v, loaded := c.GetOrAdd("a", 1)
	require.False(t, loaded)
	require.Equal(t, 1, v)
	v, loaded = c.GetOrAdd("a", 2)
	require.True(t, loaded)
	require.Equal(t, 1, v)

	// Concurrent callers all end up with one value.
	var wg sync.WaitGroup
	got := make([]int, 16)
	for i := range got {
		wg.Add(1)
		go func() { defer wg.Done(); got[i], _ = c.GetOrAdd("shared", i+100) }()
	}
	wg.Wait()
	for _, g := range got {
		require.Equal(t, got[0], g)
	}
}
