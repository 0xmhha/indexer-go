package jsonrpc

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/0xmhha/indexer-go/internal/constants"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// FilterType represents the type of filter
type FilterType int

const (
	// LogFilterType is for event log filtering
	LogFilterType FilterType = iota
	// BlockFilterType is for new block notifications
	BlockFilterType
	// PendingTxFilterType is for pending transaction notifications
	PendingTxFilterType
)

// Filter represents an active filter.
//
// The FilterManager owns the filters it holds. GetFilter returns a shallow
// copy: changing the copy does not change the stored filter, which only
// SetPollPoint, UpdateLastPollBlock and UpdateLastPendingTxIndex update
// (under the manager's lock). LogFilter is shared with the stored filter, so
// it must not change after NewFilter.
type Filter struct {
	// ID is the unique filter identifier
	ID string

	// Type is the filter type
	Type FilterType

	// LogFilter contains the log filter criteria (only for LogFilterType)
	LogFilter *port.LogFilter

	// LastPollBlock tracks the last block checked for changes
	LastPollBlock uint64

	// LastPollHash is the hash of block LastPollBlock when it was checked.
	// If that block later leaves the canonical chain, the next poll walks
	// the orphaned blocks back to the fork (see reorgSince).
	LastPollHash common.Hash

	// LastPendingTxIndex tracks the last pending tx index seen (for PendingTxFilterType)
	LastPendingTxIndex uint64

	// CreatedAt is when the filter was created
	CreatedAt time.Time

	// LastPollAt is when the filter was last polled
	LastPollAt time.Time

	// Decode indicates whether to decode logs using ABI
	Decode bool

	// Client is the address of the client that created the filter, or
	// fallbackClient. It counts against that client's cap.
	Client string
}

// FilterManager manages active filters
type FilterManager struct {
	filters     map[string]*Filter
	mu          sync.RWMutex
	perClient   map[string]int // active filters by Filter.Client
	maxClient   int            // most filters one client may hold
	timeout     time.Duration
	cleanupDone chan struct{}
	ctx         context.Context
	cancel      context.CancelFunc

	// pendingPool tracks pending transactions for PendingTxFilterType filters
	pendingPool *PendingPool

	// randRead fills its argument with random bytes (crypto/rand.Read);
	// tests replace it.
	randRead func([]byte) (int, error)
}

// NewFilterManager creates a new filter manager.
// The provided parent context controls the lifecycle of background goroutines.
func NewFilterManager(parentCtx context.Context, timeout time.Duration) *FilterManager {
	ctx, cancel := context.WithCancel(parentCtx)
	fm := &FilterManager{
		filters:     make(map[string]*Filter),
		perClient:   make(map[string]int),
		maxClient:   constants.DefaultJSONRPCMaxFiltersPerClient,
		randRead:    rand.Read,
		timeout:     timeout,
		cleanupDone: make(chan struct{}),
		ctx:         ctx,
		cancel:      cancel,
	}

	// Start cleanup goroutine
	go fm.cleanupLoop()

	return fm
}

// NewFilterManagerWithPendingPool creates a new filter manager with pending transaction support
func NewFilterManagerWithPendingPool(parentCtx context.Context, timeout time.Duration, pendingPool *PendingPool) *FilterManager {
	fm := NewFilterManager(parentCtx, timeout)
	fm.pendingPool = pendingPool
	return fm
}

// SetPendingPool sets the pending transaction pool
func (fm *FilterManager) SetPendingPool(pool *PendingPool) {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	fm.pendingPool = pool
}

// fallbackClient is the owner of filters created without a client address
// (internal calls, tests). They share one bucket and one cap.
const fallbackClient = "(no client address)"

// SetMaxFiltersPerClient sets how many active filters one client address may
// hold. A value below 1 is ignored.
func (fm *FilterManager) SetMaxFiltersPerClient(n int) {
	if n < 1 {
		return
	}
	fm.mu.Lock()
	defer fm.mu.Unlock()
	fm.maxClient = n
}

// MaxFiltersPerClient returns how many active filters one client may hold.
func (fm *FilterManager) MaxFiltersPerClient() int {
	fm.mu.RLock()
	defer fm.mu.RUnlock()
	return fm.maxClient
}

// NewFilter creates a filter for no particular client: it counts against the
// shared fallback bucket. See NewFilterForClient.
func (fm *FilterManager) NewFilter(filterType FilterType, logFilter *port.LogFilter, lastBlock uint64, decode bool) (string, error) {
	return fm.NewFilterForClient(fallbackClient, filterType, logFilter, lastBlock, decode)
}

// NewFilterForClient creates a new filter owned by client and returns its ID.
// It fails with ErrTooManyClientFilters when the client holds its cap of
// filters, with ErrTooManyFilters when the manager holds maxFilters, and when
// the system cannot give random bytes for the ID. Removing or expiring a
// filter returns its slot to its client.
func (fm *FilterManager) NewFilterForClient(client string, filterType FilterType, logFilter *port.LogFilter, lastBlock uint64, decode bool) (string, error) {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	if len(fm.filters) >= maxFilters {
		return "", ErrTooManyFilters
	}
	if fm.perClient[client] >= fm.maxClient {
		return "", ErrTooManyClientFilters
	}
	id, err := fm.generateID()
	if err != nil {
		return "", err
	}
	now := time.Now()

	filter := &Filter{
		ID:            id,
		Type:          filterType,
		LogFilter:     logFilter,
		LastPollBlock: lastBlock,
		CreatedAt:     now,
		LastPollAt:    now,
		Decode:        decode,
		Client:        client,
	}

	// For pending transaction filters, initialize the last index to current pool index
	if filterType == PendingTxFilterType && fm.pendingPool != nil {
		filter.LastPendingTxIndex = fm.pendingPool.CurrentIndex()
	}

	fm.filters[id] = filter
	fm.perClient[client]++
	return id, nil
}

// GetFilter returns a snapshot of the filter with the given ID and records
// that it was polled now. The snapshot is a shallow copy taken under the
// lock, so callers read it without racing with the poll-point updates.
func (fm *FilterManager) GetFilter(id string) (*Filter, bool) {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	filter, exists := fm.filters[id]
	if !exists {
		return nil, false
	}
	filter.LastPollAt = time.Now()
	snapshot := *filter
	return &snapshot, true
}

// UpdateLastPollBlock updates the last polled block for a filter
func (fm *FilterManager) UpdateLastPollBlock(id string, blockNumber uint64) {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	if filter, exists := fm.filters[id]; exists {
		filter.LastPollBlock = blockNumber
		filter.LastPollAt = time.Now()
	}
}

// SetPollPoint records the last block a filter has seen and its hash.
func (fm *FilterManager) SetPollPoint(id string, blockNumber uint64, hash common.Hash) {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	if filter, exists := fm.filters[id]; exists {
		filter.LastPollBlock = blockNumber
		filter.LastPollHash = hash
		filter.LastPollAt = time.Now()
	}
}

// maxReorgWalk bounds how many orphaned blocks a poll follows back.
const maxReorgWalk = 4096

// reorgSince checks whether the block a filter last saw is still canonical.
// If a reorganization removed it, it follows the orphaned blocks from that
// block through their parents down to the newest canonical ancestor (the
// fork) and returns the fork height and the removed blocks the filter had
// seen, newest first. Without a reorganization it returns the filter's last
// block and no removed blocks. When the removed blocks are not available
// (storage without orphans) it also returns the last block, as before.
func reorgSince(ctx context.Context, store port.QueryStore, filter *Filter) (uint64, []*port.OrphanedBlock, error) {
	if filter.LastPollHash == (common.Hash{}) {
		return filter.LastPollBlock, nil, nil
	}
	canonical := func(n uint64, hash common.Hash) (bool, error) {
		b, err := store.GetBlock(ctx, n)
		if errors.Is(err, port.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return b.Hash == hash, nil
	}
	if ok, err := canonical(filter.LastPollBlock, filter.LastPollHash); ok || err != nil {
		return filter.LastPollBlock, nil, err
	}
	orphans, ok := store.(port.OrphanReader)
	if !ok {
		return filter.LastPollBlock, nil, nil
	}

	var removed []*port.OrphanedBlock
	hash := filter.LastPollHash
	for len(removed) < maxReorgWalk {
		ob, err := orphans.GetOrphanedBlock(ctx, hash)
		if errors.Is(err, port.ErrNotFound) {
			break // not recorded as removed: cannot follow further
		}
		if err != nil {
			return 0, nil, err
		}
		removed = append(removed, ob)
		if ob.Block.Number == 0 {
			return 0, removed, nil
		}
		parent := ob.Block.Number - 1
		ok, err := canonical(parent, ob.Block.ParentHash)
		if err != nil {
			return 0, nil, err
		}
		if ok {
			return parent, removed, nil
		}
		hash = ob.Block.ParentHash
	}
	if len(removed) == 0 {
		return filter.LastPollBlock, nil, nil
	}
	// The chain of removed blocks ends without reaching a canonical
	// ancestor: resume below the lowest removed block.
	return removed[len(removed)-1].Block.Number - 1, removed, nil
}

// removedLogs returns the logs of removed blocks that match the filter,
// marked removed, newest first (as go-ethereum reports them).
func removedLogs(removed []*port.OrphanedBlock, filter *port.LogFilter) []*model.Log {
	var out []*model.Log
	for _, ob := range removed {
		for i := len(ob.Receipts) - 1; i >= 0; i-- {
			logs := ob.Receipts[i].Logs
			for j := len(logs) - 1; j >= 0; j-- {
				l := logs[j]
				log := &model.Log{
					Address: l.Address, Topics: l.Topics, Data: l.Data,
					BlockNumber: l.BlockNumber, BlockHash: l.BlockHash, TxHash: l.TxHash,
					TxIndex: l.TxIndex, Index: l.Index, Removed: true,
				}
				if filter == nil || filter.Matches(log) {
					out = append(out, log)
				}
			}
		}
	}
	return out
}

// RemoveFilter removes a filter by ID
func (fm *FilterManager) RemoveFilter(id string) bool {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	_, exists := fm.filters[id]
	if exists {
		fm.deleteLocked(id)
	}
	return exists
}

// FilterCount returns the number of active filters
func (fm *FilterManager) FilterCount() int {
	fm.mu.RLock()
	defer fm.mu.RUnlock()
	return len(fm.filters)
}

// Close stops the filter manager and cleanup goroutine
func (fm *FilterManager) Close() {
	fm.cancel()
	<-fm.cleanupDone

	// Note: PendingPool should be closed separately if created externally
	// Only close if owned by FilterManager
}

// filterIDBytes is the entropy of a filter ID: 128 bits, so a caller cannot
// guess another caller's ID.
const filterIDBytes = 16

// maxFilters is the most filters a manager holds at once. Filters expire
// after the manager's timeout, so the limit only bites while they are
// created faster than they expire.
const maxFilters = 4096

// ErrTooManyFilters is returned by NewFilter when maxFilters filters are active.
var ErrTooManyFilters = errors.New("jsonrpc: too many active filters")

// ErrTooManyClientFilters is returned by NewFilterForClient when the client
// already holds its cap of active filters.
var ErrTooManyClientFilters = errors.New("jsonrpc: too many active filters for this client")

// errFilterIDCollision is returned when two random IDs in a row were taken.
var errFilterIDCollision = errors.New("jsonrpc: could not draw an unused filter id")

// generateID draws a random filter ID that no active filter has, trying
// twice. The caller holds fm.mu.
func (fm *FilterManager) generateID() (string, error) {
	var buf [filterIDBytes]byte
	for attempt := 0; attempt < 2; attempt++ {
		if _, err := fm.randRead(buf[:]); err != nil {
			return "", fmt.Errorf("jsonrpc: read random filter id: %w", err)
		}
		id := hexutil.Encode(buf[:])
		if _, taken := fm.filters[id]; !taken {
			return id, nil
		}
	}
	return "", errFilterIDCollision
}

// cleanupLoop periodically removes expired filters
func (fm *FilterManager) cleanupLoop() {
	defer close(fm.cleanupDone)

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-fm.ctx.Done():
			return
		case <-ticker.C:
			fm.cleanup()
		}
	}
}

// cleanup removes expired filters
func (fm *FilterManager) cleanup() {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	now := time.Now()
	for id, filter := range fm.filters {
		if now.Sub(filter.LastPollAt) > fm.timeout {
			fm.deleteLocked(id)
		}
	}
}

// deleteLocked removes a filter and returns its slot to its client. The
// caller holds fm.mu and knows the filter exists.
func (fm *FilterManager) deleteLocked(id string) {
	client := fm.filters[id].Client
	delete(fm.filters, id)
	if fm.perClient[client]--; fm.perClient[client] <= 0 {
		delete(fm.perClient, client)
	}
}

// maxPollAttempts bounds how often a poll is read again because the chain
// changed while it was read.
const maxPollAttempts = 3

// tip returns the latest indexed height and the hash of that block (zero
// when there is none).
func tip(ctx context.Context, store port.QueryStore) (uint64, common.Hash, error) {
	height, err := store.GetLatestHeight(ctx)
	if err != nil && !errors.Is(err, port.ErrNotFound) {
		return 0, common.Hash{}, err
	}
	hash, err := hashAt(ctx, store, height)
	return height, hash, err
}

// hashAt returns the hash of the stored block at height (zero if none).
func hashAt(ctx context.Context, store port.QueryStore, height uint64) (common.Hash, error) {
	b, err := store.GetBlock(ctx, height)
	if errors.Is(err, port.ErrNotFound) {
		return common.Hash{}, nil
	}
	if err != nil {
		return common.Hash{}, err
	}
	return b.Hash, nil
}

// readStable runs read for the chain up to the current tip and returns the
// tip it read. A reorganization that completes while read runs replaces
// the tip block, so the tip hash is checked again afterwards and the read is
// repeated; the hash returned is the one read before, so if the chain still
// changed, the next poll sees that block removed and reports from the fork.
func readStable(ctx context.Context, store port.QueryStore, read func(height uint64) error) (uint64, common.Hash, error) {
	var (
		height uint64
		hash   common.Hash
		err    error
	)
	for attempt := 0; attempt < maxPollAttempts; attempt++ {
		if height, hash, err = tip(ctx, store); err != nil {
			return 0, common.Hash{}, err
		}
		if err = read(height); err != nil {
			return 0, common.Hash{}, err
		}
		after, err := hashAt(ctx, store, height)
		if err != nil {
			return 0, common.Hash{}, err
		}
		if after == hash {
			break
		}
	}
	return height, hash, nil
}

// GetLogsSinceLastPoll returns new logs since the last poll for a log
// filter, with the height and hash of the last block it read.
func (fm *FilterManager) GetLogsSinceLastPoll(ctx context.Context, store port.QueryStore, filterID string) ([]*model.Log, uint64, common.Hash, error) {
	filter, exists := fm.GetFilter(filterID)
	if !exists || filter.Type != LogFilterType {
		return nil, 0, common.Hash{}, nil
	}

	var logs []*model.Log
	height, hash, err := readStable(ctx, store, func(currentHeight uint64) error {
		// Logs of blocks a reorganization removed since the last poll come
		// first, marked removed; then the logs of the canonical blocks after
		// the fork.
		from, removed, err := reorgSince(ctx, store, filter)
		if err != nil {
			return err
		}
		logs = removedLogs(removed, filter.LogFilter)
		if currentHeight <= from {
			return nil
		}
		added, err := store.GetLogs(ctx, &port.LogFilter{
			FromBlock: from + 1,
			ToBlock:   currentHeight,
			Addresses: filter.LogFilter.Addresses,
			Topics:    filter.LogFilter.Topics,
		})
		if err != nil {
			return err
		}
		logs = append(logs, added...)
		return nil
	})
	if err != nil {
		return nil, 0, common.Hash{}, err
	}
	return logs, height, hash, nil
}

// GetBlockHashesSinceLastPoll returns new block hashes since the last poll
// for a block filter, with the height and hash of the last block it read.
func (fm *FilterManager) GetBlockHashesSinceLastPoll(ctx context.Context, store port.QueryStore, filterID string) ([]common.Hash, uint64, common.Hash, error) {
	filter, exists := fm.GetFilter(filterID)
	if !exists || filter.Type != BlockFilterType {
		return nil, 0, common.Hash{}, nil
	}

	var hashes []common.Hash
	height, hash, err := readStable(ctx, store, func(currentHeight uint64) error {
		hashes = nil
		// After a reorganization, report the new canonical blocks from the fork.
		from, _, err := reorgSince(ctx, store, filter)
		if err != nil {
			return err
		}
		for blockNum := from + 1; blockNum <= currentHeight; blockNum++ {
			// The model keeps the hash the chain reports (go-ethereum's
			// recomputed hash is wrong for WBFT blocks).
			block, err := store.GetBlock(ctx, blockNum)
			if errors.Is(err, port.ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}
			hashes = append(hashes, block.Hash)
		}
		return nil
	})
	if err != nil {
		return nil, 0, common.Hash{}, err
	}
	return hashes, height, hash, nil
}

// GetPendingTransactionsSinceLastPoll returns new pending transactions since the last poll
// Returns pending transaction hashes that have been seen since the filter's last poll
func (fm *FilterManager) GetPendingTransactionsSinceLastPoll(ctx context.Context, store port.QueryStore, filterID string) ([]common.Hash, error) {
	filter, exists := fm.GetFilter(filterID)
	if !exists {
		return nil, nil
	}

	if filter.Type != PendingTxFilterType {
		return nil, nil
	}

	// Check if pending pool is configured
	fm.mu.RLock()
	pool := fm.pendingPool
	fm.mu.RUnlock()

	if pool == nil {
		// No pending pool configured, return empty list
		return []common.Hash{}, nil
	}

	// Get transactions since the last poll index
	hashes, newIndex := pool.GetTransactionsSince(filter.LastPendingTxIndex)

	// Update the filter's last pending tx index
	fm.UpdateLastPendingTxIndex(filterID, newIndex)

	return hashes, nil
}

// UpdateLastPendingTxIndex updates the last seen pending tx index for a filter
func (fm *FilterManager) UpdateLastPendingTxIndex(id string, index uint64) {
	fm.mu.Lock()
	defer fm.mu.Unlock()

	if filter, exists := fm.filters[id]; exists {
		filter.LastPendingTxIndex = index
		filter.LastPollAt = time.Now()
	}
}

// GetPendingPoolSize returns the number of pending transactions in the pool
// Returns 0 if no pending pool is configured
func (fm *FilterManager) GetPendingPoolSize() int {
	fm.mu.RLock()
	pool := fm.pendingPool
	fm.mu.RUnlock()

	if pool == nil {
		return 0
	}
	return pool.Size()
}
