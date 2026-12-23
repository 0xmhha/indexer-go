package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// buildTimeout bounds every wait of these tests.
const buildTimeout = 5 * time.Second

// gatedStore holds a chain's handler build at the reader reservation until
// release is called.
type gatedStore struct {
	asmReserving
	attempts atomic.Int32
	refuse   atomic.Bool
	entered  chan struct{} // receives once per attempt
	gate     chan struct{}
	release  func()
}

func newGatedStore() *gatedStore {
	s := &gatedStore{entered: make(chan struct{}, 64), gate: make(chan struct{})}
	s.release = sync.OnceFunc(func() { close(s.gate) })
	return s
}

func (s *gatedStore) ReserveQueryReader(ctx context.Context) (port.QueryReaderLease, error) {
	s.attempts.Add(1)
	s.entered <- struct{}{}
	<-s.gate
	if s.refuse.Load() {
		return nil, errors.New("no reader")
	}
	return s.asmReserving.ReserveQueryReader(ctx)
}

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(buildTimeout):
		require.FailNow(t, "timed out waiting for "+what)
		panic("unreachable")
	}
}

// chainGet requests a chain's playground in a goroutine.
func chainGet(s *Server, id string) <-chan *httptest.ResponseRecorder {
	ch := make(chan *httptest.ResponseRecorder, 1)
	go func() { ch <- asmDo(s, http.MethodGet, "/chains/"+id+"/playground", "") }()
	return ch
}

// gatedServer serves chains over stores; every gate is opened before the
// server stops.
func gatedServer(t *testing.T, chains *asmChains, gated ...*gatedStore) *Server {
	t.Helper()
	s := asmServer(t, asmConfig(reserving), nil, &ServerOptions{Chains: chains})
	t.Cleanup(func() {
		for _, g := range gated {
			g.release()
		}
	})
	return s
}

// A chain whose handlers are being built holds up no other chain.
func TestChainBuildHoldsUpOnlyItsChain(t *testing.T) {
	slow, fast := newGatedStore(), &asmReserving{}
	s := gatedServer(t, newAsmChains(map[string]port.QueryStore{"slow": slow, "fast": fast}), slow)

	first := chainGet(s, "slow")
	receive(t, slow.entered, "the build")
	assert.Equal(t, http.StatusOK, receive(t, chainGet(s, "fast"), "the other chain").Code)

	slow.release()
	assert.Equal(t, http.StatusOK, receive(t, first, "the built chain").Code)
}

// Concurrent first requests of a chain share one build, and its failure.
func TestChainConcurrentFirstRequestsShareOneBuild(t *testing.T) {
	for name, tc := range map[string]struct {
		refuse bool
		want   int
	}{"built": {false, http.StatusOK}, "failed": {true, http.StatusServiceUnavailable}} {
		t.Run(name, func(t *testing.T) {
			store := newGatedStore()
			store.refuse.Store(tc.refuse)
			s := gatedServer(t, newAsmChains(map[string]port.QueryStore{"a": store}), store)

			requests := []<-chan *httptest.ResponseRecorder{chainGet(s, "a")}
			receive(t, store.entered, "the build")
			for range 7 {
				requests = append(requests, chainGet(s, "a"))
			}
			store.release()
			for _, r := range requests {
				assert.Equal(t, tc.want, receive(t, r, "a request").Code)
			}
			assert.EqualValues(t, 1, store.attempts.Load())
		})
	}
}

// A store that replaces the one being built over is the one served.
func TestChainStoreReplacedDuringBuild(t *testing.T) {
	old, next := newGatedStore(), &asmReserving{}
	bus := asmBus(t)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", old, bus)
	s := gatedServer(t, chains, old)

	first := chainGet(s, "a")
	receive(t, old.entered, "the build")
	chains.set("a", next, bus)
	old.release()

	assert.Equal(t, http.StatusOK, receive(t, first, "the request").Code)
	assert.EqualValues(t, 1, next.reserved.Load(), "served from the new store")
	assert.EqualValues(t, 1, old.closed.Load(), "the outdated handlers are stopped")
	assert.Equal(t, 1, engineSubscribers(bus))
}

// Stop waits for a build in progress and stops what it built.
func TestChainStopDuringBuild(t *testing.T) {
	store := newGatedStore()
	bus := asmBus(t)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", store, bus)
	s := gatedServer(t, chains, store)

	request := chainGet(s, "a")
	receive(t, store.entered, "the build")
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop(context.Background()) }()
	select {
	case <-stopped:
		t.Error("Stop returned while handlers were being built")
	case <-time.After(50 * time.Millisecond):
	}
	store.release()

	require.NoError(t, receive(t, stopped, "Stop"))
	assert.Equal(t, http.StatusServiceUnavailable, receive(t, request, "the request").Code)
	assert.EqualValues(t, 1, store.closed.Load(), "the reader is released")
	assert.Zero(t, engineSubscribers(bus))
}

// A request whose client leaves stops waiting for another request's build.
func TestChainWaiterLeaves(t *testing.T) {
	store := newGatedStore()
	s := gatedServer(t, newAsmChains(map[string]port.QueryStore{"a": store}), store)

	first := chainGet(s, "a")
	receive(t, store.entered, "the build")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		s.Router().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/chains/a/playground", nil).WithContext(ctx))
		done <- w.Code
	}()
	assert.Equal(t, http.StatusServiceUnavailable, receive(t, done, "the request that left"))

	store.release()
	assert.Equal(t, http.StatusOK, receive(t, first, "the building request").Code)
}

// waitContext tells when lookup starts to wait for another request's build:
// Done is read only by that wait.
type waitContext struct {
	context.Context
	waiting chan struct{}
	once    sync.Once
}

func (c *waitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

// chainWait starts a lookup of a chain and returns once it waits for the
// build in progress; the channel gives its status.
func chainWait(t *testing.T, s *Server, id string) <-chan int {
	t.Helper()
	ctx := &waitContext{Context: context.Background(), waiting: make(chan struct{})}
	status := make(chan int, 1)
	go func() {
		_, code := s.chainRoutes.lookup(ctx, id)
		status <- code
	}()
	receive(t, ctx.waiting, "the request to wait")
	return status
}

// A panicking build wakes the requests that waited for it, which build again.
func TestChainPanickingBuildReleasesWaiters(t *testing.T) {
	var panics atomic.Int32
	entered, gate := make(chan struct{}, 8), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	echo := asmEchoRoute(http.MethodGet, "/ext", nil)
	build := echo.Handler
	echo.Handler = func(store port.QueryStore, logger *zap.Logger) http.Handler {
		if panics.Add(1) == 1 {
			entered <- struct{}{}
			<-gate
			panic("route constructor")
		}
		return build(store, logger)
	}
	asmRoutes(t, echo)
	s := asmServer(t, asmConfig(), nil, &ServerOptions{Chains: newAsmChains(map[string]port.QueryStore{"a": &asmStore{}})})
	t.Cleanup(release)

	first := chainGet(s, "a")
	receive(t, entered, "the build")
	second := chainWait(t, s, "a")
	release()
	assert.Equal(t, http.StatusInternalServerError, receive(t, first, "the panicking request").Code)
	assert.Equal(t, http.StatusOK, receive(t, second, "the waiting request"))
}

// expireAtOnce makes every reading of the clock later than the last by more
// than a failure is kept, so that only a wait can share a failure.
func expireAtOnce(s *Server) {
	var readings atomic.Int64
	start := time.Now()
	s.chainRoutes.now = func() time.Time { return start.Add(time.Duration(readings.Add(1)) * 2 * chainBuildRetryAfter) }
}

// A request that waited for a failed build answers as it did, however long
// ago the failure is by the time the request wakes.
func TestChainWaiterSharesFailure(t *testing.T) {
	store := newGatedStore()
	store.refuse.Store(true)
	s := gatedServer(t, newAsmChains(map[string]port.QueryStore{"a": store}), store)
	expireAtOnce(s)

	first := chainGet(s, "a")
	receive(t, store.entered, "the build")
	second := chainWait(t, s, "a")
	store.release()
	assert.Equal(t, http.StatusServiceUnavailable, receive(t, first, "the building request").Code)
	assert.Equal(t, http.StatusServiceUnavailable, receive(t, second, "the waiting request"))
	assert.EqualValues(t, 1, store.attempts.Load())
}

// hookedChains runs a hook on each reading of a chain's store, after the
// store to return was taken.
type hookedChains struct {
	*asmChains
	hook atomic.Pointer[func()]
}

func (c *hookedChains) ChainStore(id string) (port.QueryStore, *events.EventBus, bool) {
	store, bus, ok := c.asmChains.ChainStore(id)
	if hook := c.hook.Load(); hook != nil {
		(*hook)()
	}
	return store, bus, ok
}

// A request that waited for a failed build does not take its answer for a
// store that came after it.
func TestChainWaiterBuildsStoreThatFollowsFailure(t *testing.T) {
	old, next := newGatedStore(), &asmReserving{}
	old.refuse.Store(true)
	bus := asmBus(t)
	chains := &hookedChains{asmChains: newAsmChains(map[string]port.QueryStore{})}
	chains.set("a", old, bus)
	s := asmServer(t, asmConfig(reserving), nil, &ServerOptions{Chains: chains})
	t.Cleanup(old.release)

	first := chainGet(s, "a")
	receive(t, old.entered, "the build")
	second := chainWait(t, s, "a")
	// The next reading is the one that publishes the failure: the store
	// changes right after it, before the waiting request reads it.
	change := sync.OnceFunc(func() { chains.set("a", next, bus) })
	chains.hook.Store(&change)
	old.release()

	assert.Equal(t, http.StatusServiceUnavailable, receive(t, first, "the building request").Code)
	assert.Equal(t, http.StatusOK, receive(t, second, "the waiting request"))
	assert.EqualValues(t, 1, next.reserved.Load())
}

// A chain's store is read with the cache locked, so that the order of the
// readings is the order the cache changes in. One request runs at a time
// here: a lock that can be taken during a reading is not held by it.
func TestChainStoreIsReadUnderTheCacheLock(t *testing.T) {
	bus := asmBus(t)
	chains := &hookedChains{asmChains: newAsmChains(map[string]port.QueryStore{})}
	chains.set("a", &asmReserving{}, bus)
	s := asmServer(t, asmConfig(reserving), nil, &ServerOptions{Chains: chains})
	var readings, unlocked atomic.Int32
	check := func() {
		readings.Add(1)
		if s.chainRoutes.mu.TryLock() {
			s.chainRoutes.mu.Unlock()
			unlocked.Add(1)
		}
	}
	chains.hook.Store(&check)

	for range 2 { // a build, then the cached handlers
		assert.Equal(t, http.StatusOK, asmDo(s, http.MethodGet, "/chains/a/playground", "").Code)
	}
	assert.EqualValues(t, 3, readings.Load())
	assert.Zero(t, unlocked.Load())
}

// A failed build answers its chain's requests for a short time without
// being tried again; another store is tried at once.
func TestChainFailedBuildIsKeptBriefly(t *testing.T) {
	store, next := newGatedStore(), &asmReserving{}
	store.release()
	store.refuse.Store(true)
	bus := asmBus(t)
	chains := newAsmChains(map[string]port.QueryStore{})
	chains.set("a", store, bus)
	s := gatedServer(t, chains, store)
	var elapsed atomic.Int64
	start := time.Now()
	s.chainRoutes.now = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	get := func() int { return asmDo(s, http.MethodGet, "/chains/a/playground", "").Code }

	for _, at := range []time.Duration{0, 0, chainBuildRetryAfter - time.Nanosecond} {
		elapsed.Store(int64(at))
		assert.Equal(t, http.StatusServiceUnavailable, get())
	}
	assert.EqualValues(t, 1, store.attempts.Load())

	elapsed.Store(int64(chainBuildRetryAfter))
	assert.Equal(t, http.StatusServiceUnavailable, get())
	assert.EqualValues(t, 2, store.attempts.Load())

	chains.set("a", next, bus)
	assert.Equal(t, http.StatusOK, get())
}
