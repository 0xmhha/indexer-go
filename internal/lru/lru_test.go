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
