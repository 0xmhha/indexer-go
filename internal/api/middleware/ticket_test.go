package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// manualClock is a clock tests move by hand.
type manualClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *manualClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func keyContext(label string, scopes ...Scope) context.Context {
	return WithAPIKeyScopes(WithAPIKeyLabel(context.Background(), label), scopes)
}

func TestTicketRedeemsOnceAsItsKey(t *testing.T) {
	store := NewTicketStore(nil, bytes.NewReader(bytes.Repeat([]byte{7}, ticketBytes)))
	ticket, expires, err := store.Issue(keyContext("alice", ScopeOpsAdmin))
	require.NoError(t, err)
	assert.Equal(t, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, ticketBytes)), ticket)
	assert.WithinDuration(t, time.Now().Add(TicketTTL), expires, time.Second)
	assert.Contains(t, store.tickets, sha256.Sum256([]byte(ticket)), "kept as a digest")

	ctx, ok := store.Redeem(context.Background(), ticket)
	require.True(t, ok)
	label, _ := APIKeyFromContext(ctx)
	assert.Equal(t, "alice", label)
	assert.True(t, HasScope(ctx, ScopeOpsAdmin))
	assert.False(t, HasScope(ctx, ScopeNotifyWrite), "only the key's scopes")
	assert.True(t, authenticatedByTicket(ctx))

	_, ok = store.Redeem(context.Background(), ticket)
	assert.False(t, ok, "used")
	_, ok = store.Redeem(context.Background(), "unknown")
	assert.False(t, ok)
	assert.Empty(t, store.tickets)
	assert.Empty(t, store.perKey)
}

func TestTicketExpiresAtItsLimit(t *testing.T) {
	clock := &manualClock{now: time.Unix(1000, 0)}
	store := NewTicketStore(clock.Now, nil)
	early, _, err := store.Issue(keyContext("alice"))
	require.NoError(t, err)
	late, _, err := store.Issue(keyContext("alice"))
	require.NoError(t, err)

	clock.advance(TicketTTL - time.Nanosecond)
	_, ok := store.Redeem(context.Background(), early)
	assert.True(t, ok, "just before the limit")
	clock.advance(time.Nanosecond)
	_, ok = store.Redeem(context.Background(), late)
	assert.False(t, ok, "at the limit")
	assert.Empty(t, store.tickets)
}

func TestTicketLimits(t *testing.T) {
	clock := &manualClock{now: time.Unix(1000, 0)}
	store := NewTicketStore(clock.Now, nil)
	for range MaxTicketsPerKey {
		_, _, err := store.Issue(keyContext("alice"))
		require.NoError(t, err)
	}
	_, _, err := store.Issue(keyContext("alice"))
	require.ErrorIs(t, err, ErrTooManyTickets, "per key")
	other, _, err := store.Issue(keyContext("bob"))
	require.NoError(t, err, "another key is not limited by alice")

	for i := len(store.tickets); i < MaxTickets; i++ {
		_, _, err := store.Issue(keyContext(string(rune('A' + i/MaxTicketsPerKey))))
		require.NoError(t, err)
	}
	_, _, err = store.Issue(keyContext("carol"))
	require.ErrorIs(t, err, ErrTooManyTickets, "total")

	_, ok := store.Redeem(context.Background(), other)
	require.True(t, ok)
	_, _, err = store.Issue(keyContext("carol"))
	require.NoError(t, err, "a redeemed ticket frees its place")

	clock.advance(TicketTTL)
	_, _, err = store.Issue(keyContext("alice"))
	require.NoError(t, err, "expired tickets are removed on issue")
	assert.Len(t, store.tickets, 1)
	assert.Equal(t, map[string]int{"alice": 1}, store.perKey)
}

func TestTicketIssueErrors(t *testing.T) {
	_, _, err := NewTicketStore(nil, nil).Issue(context.Background())
	require.ErrorIs(t, err, ErrNoAPIKey)

	boom := errors.New("no entropy")
	store := NewTicketStore(nil, iotest.ErrReader(boom))
	_, _, err = store.Issue(keyContext("alice"))
	require.ErrorIs(t, err, boom)
	assert.Empty(t, store.tickets)
}

func TestTicketConcurrentRedeemSucceedsOnce(t *testing.T) {
	const redeemers = 16
	store := NewTicketStore(nil, nil)
	ticket, _, err := store.Issue(keyContext("alice"))
	require.NoError(t, err)

	var won atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range redeemers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := store.Redeem(context.Background(), ticket); ok {
				won.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	assert.EqualValues(t, 1, won.Load())
}
