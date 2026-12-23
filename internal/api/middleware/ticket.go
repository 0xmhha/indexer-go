package middleware

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	// TicketQueryParam is the query parameter a WebSocket request presents
	// its ticket in.
	TicketQueryParam = "ticket"
	// TicketTTL is how long a ticket can be redeemed after it is issued.
	TicketTTL = 30 * time.Second
	// MaxTickets is the most outstanding tickets a store holds.
	MaxTickets = 4096
	// MaxTicketsPerKey is the most outstanding tickets of one key label.
	MaxTicketsPerKey = 16

	ticketBytes = 32
)

// ErrTooManyTickets means a new ticket would exceed MaxTickets or
// MaxTicketsPerKey.
var ErrTooManyTickets = errors.New("too many outstanding tickets")

// TicketStore holds the single-use tickets a browser exchanges its API key
// for, because it cannot set headers on a WebSocket request. Tickets live
// in this process only, as digests. It is safe for concurrent use and runs
// no goroutine: expired tickets are removed when tickets are issued.
type TicketStore struct {
	now    func() time.Time
	random io.Reader

	mu      sync.Mutex
	tickets map[[sha256.Size]byte]ticketEntry
	perKey  map[string]int
}

// ticketEntry is the identity a ticket stands for.
type ticketEntry struct {
	label   string
	scopes  []Scope
	expires time.Time
}

// NewTicketStore returns an empty store. A nil now or random selects
// time.Now or crypto/rand; given ones must be safe for concurrent use.
func NewTicketStore(now func() time.Time, random io.Reader) *TicketStore {
	if now == nil {
		now = time.Now
	}
	if random == nil {
		random = rand.Reader
	}
	return &TicketStore{
		now:     now,
		random:  random,
		tickets: map[[sha256.Size]byte]ticketEntry{},
		perKey:  map[string]int{},
	}
}

// Issue returns a new ticket for the identity of the accepted API key in
// ctx, and when it expires. It returns ErrNoAPIKey without a key and
// ErrTooManyTickets over a limit.
func (s *TicketStore) Issue(ctx context.Context) (string, time.Time, error) {
	label, ok := APIKeyFromContext(ctx)
	if !ok {
		return "", time.Time{}, ErrNoAPIKey
	}
	scopes, loaded := ctx.Value(scopesContextKey{}).([]Scope)
	if !loaded {
		scopes = DefaultScopes()
	}
	raw := make([]byte, ticketBytes)
	if _, err := io.ReadFull(s.random, raw); err != nil {
		return "", time.Time{}, fmt.Errorf("read random bytes: %w", err)
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for digest, e := range s.tickets {
		if !now.Before(e.expires) {
			s.remove(digest, e.label)
		}
	}
	if len(s.tickets) >= MaxTickets || s.perKey[label] >= MaxTicketsPerKey {
		return "", time.Time{}, ErrTooManyTickets
	}
	expires := now.Add(TicketTTL)
	s.tickets[sha256.Sum256([]byte(ticket))] = ticketEntry{label: label, scopes: scopes, expires: expires}
	s.perKey[label]++
	return ticket, expires, nil
}

// Redeem consumes a ticket and returns ctx carrying the identity of the key
// it was issued to. It reports false for an unknown, used or expired
// ticket; of concurrent calls with one ticket, one succeeds.
func (s *TicketStore) Redeem(ctx context.Context, ticket string) (context.Context, bool) {
	digest := sha256.Sum256([]byte(ticket))
	s.mu.Lock()
	e, ok := s.tickets[digest]
	if ok {
		s.remove(digest, e.label)
		ok = s.now().Before(e.expires)
	}
	s.mu.Unlock()
	if !ok {
		return ctx, false
	}
	ctx = WithAPIKeyScopes(WithAPIKeyLabel(ctx, e.label), e.scopes)
	return context.WithValue(ctx, ticketContextKey{}, true), true
}

// remove deletes a ticket; the caller holds mu.
func (s *TicketStore) remove(digest [sha256.Size]byte, label string) {
	delete(s.tickets, digest)
	if s.perKey[label]--; s.perKey[label] == 0 {
		delete(s.perKey, label)
	}
}

// ticketContextKey marks a request authenticated by a redeemed ticket.
type ticketContextKey struct{}

func authenticatedByTicket(ctx context.Context) bool {
	ok, _ := ctx.Value(ticketContextKey{}).(bool)
	return ok
}

// TicketAuth returns a middleware that authenticates the requests accepts
// selects by their ticket parameter; it runs before the API key middleware,
// which then needs no key for them. Other requests, and requests without
// the parameter, pass unchanged. A present ticket must be valid (401), and
// a request with both a ticket and an API key is refused (400) without
// consuming the ticket, so that one identity is never chosen silently.
func TicketAuth(store *TicketStore, accepts func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !accepts(r) {
				next.ServeHTTP(w, r)
				return
			}
			values, present := r.URL.Query()[TicketQueryParam]
			if !present {
				next.ServeHTTP(w, r)
				return
			}
			if requestAPIKey(r) != "" {
				WriteCodedError(w, http.StatusBadRequest, "BAD_REQUEST", "send either an API key or a ticket, not both")
				return
			}
			if len(values) == 1 {
				if ctx, ok := store.Redeem(r.Context(), values[0]); ok {
					next.ServeHTTP(w, r.WithContext(ctx))
					return
				}
			}
			WriteCodedError(w, http.StatusUnauthorized, "UNAUTHENTICATED", "invalid or expired ticket")
		})
	}
}
