package ai

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/pkg/anomaly"
	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// MaxAnswerBytes is the most bytes a dossier or a fund flow encodes to. The
// limits on their parts keep them below it (TestAnswersStayWithinTheLimit).
const MaxAnswerBytes = 64 << 10

// DefaultTimeout is how long one request may read, and DefaultQueryTimeout
// one query of the store within it.
const (
	DefaultTimeout      = 10 * time.Second
	DefaultQueryTimeout = 2 * time.Second
)

var (
	// ErrInvalidRequest is a request the facade does not read for.
	ErrInvalidRequest = errors.New("invalid agent data request")
	// ErrDeadline is a request that reached the facade's time limit. It has
	// no partial answer, and is also a context.DeadlineExceeded.
	ErrDeadline = errors.New("agent data request ran out of time")
)

// Store is what every answer needs of a storage. The rest is taken by type
// assertion, and a part a store does not keep is reported as not available:
// port.AddressTransactionsNewestFirst, port.BalanceRecordChecker,
// port.ExecutionSnapshotPolicy, port.QuerySnapshotter, the feature states
// and the readers declared in this file.
type Store interface {
	GetLatestHeight(ctx context.Context) (uint64, error)
	GetTransaction(ctx context.Context, hash common.Hash) (*model.Transaction, *port.TxLocation, error)
	GetReceipt(ctx context.Context, hash common.Hash) (*model.Receipt, error)
	GetTransactions(ctx context.Context, hashes []common.Hash) ([]*model.Transaction, []*port.TxLocation, error)
	GetReceipts(ctx context.Context, hashes []common.Hash) ([]*model.Receipt, error)
}

type featureReader interface {
	FeatureStates(ctx context.Context) (map[string]port.FeatureState, error)
}

type balanceReader interface {
	GetAddressBalance(ctx context.Context, addr common.Address, blockNumber uint64) (*big.Int, error)
}

type transferReader interface {
	GetERC20TransfersByAddress(ctx context.Context, address common.Address, isFrom bool, page port.Page) ([]*port.ERC20Transfer, string, error)
}

type creationReader interface {
	GetContractCreation(ctx context.Context, contract common.Address) (*port.ContractCreation, error)
}

type verificationReader interface {
	GetContractVerification(ctx context.Context, address common.Address) (*port.ContractVerification, error)
}

type metadataReader interface {
	GetTokenMetadata(ctx context.Context, address common.Address) (*port.TokenMetadata, error)
}

// AnomalyReader reads the findings about a subject.
type AnomalyReader interface {
	// RecentAnomalies returns up to limit findings about subject made at
	// blocks up to maxBlock, newest first. Invalidated findings are not
	// returned.
	RecentAnomalies(ctx context.Context, subject anomaly.Subject, maxBlock uint64, limit int) ([]anomaly.Finding, error)
}

// AgentEnricher adds notes of its own to a dossier, such as those of a model.
// The core never calls it and has no implementation: whoever builds on this
// package calls it. What it returns is text the program did not make.
type AgentEnricher interface {
	EnrichDossier(ctx context.Context, d Dossier) ([]Untrusted, error)
}

// Options are the sources of a Facade besides its store. The zero value is
// usable.
type Options struct {
	// Anomalies reads recent findings; nil reports them as not available.
	Anomalies AnomalyReader
	// CoinContract is the contract whose Transfer logs are moves of the native
	// coin, not of a token (chains.NativeCoinContract); nil when the chain
	// has none.
	CoinContract *common.Address
	// Timeout is how long one request may read; zero is DefaultTimeout. A
	// request that reaches it fails with ErrDeadline, on every store. In
	// execution mode a request holds one connection of the store until it
	// ends, so a server also has to bound how many run at once.
	Timeout time.Duration
	// QueryTimeout is how long one read of a port may take; zero is
	// DefaultQueryTimeout. A read that reaches it fails the request with
	// port.ErrQueryTimeout. A structured query has the store's own limit
	// instead, and the answer goes on without it.
	QueryTimeout time.Duration
}

// Facade answers an agent from what a storage holds. It asks no node, writes
// nothing and starts no goroutine. It is safe for concurrent use when its
// store and readers are.
type Facade struct {
	store Store
	opts  Options
}

// New returns a facade over store.
func New(store Store, opts Options) (*Facade, error) {
	switch {
	case store == nil || isNil(store):
		return nil, fmt.Errorf("%w: no store", ErrInvalidRequest)
	case opts.Anomalies != nil && isNil(opts.Anomalies):
		return nil, fmt.Errorf("%w: a nil anomaly reader", ErrInvalidRequest)
	case opts.Timeout < 0 || opts.QueryTimeout < 0:
		return nil, fmt.Errorf("%w: negative timeout", ErrInvalidRequest)
	}
	if opts.Timeout == 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.QueryTimeout == 0 {
		opts.QueryTimeout = DefaultQueryTimeout
	}
	if opts.CoinContract != nil {
		native := *opts.CoinContract
		opts.CoinContract = &native
	}
	return &Facade{store: store, opts: opts}, nil
}

// isNil reports a nil value held by an interface.
func isNil(v any) bool {
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return r.IsNil()
	}
	return false
}

// view is one request's reading of the store.
type view struct {
	height   uint64
	snapshot bool
}

// read runs fn in the store's read snapshot, if it has one, at the height
// the store is at, within the facade's time limit.
func (f *Facade) read(ctx context.Context, fn func(context.Context, view) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The limit is the facade's own unless the caller's ends first.
	deadline, limited := ctx.Deadline()
	own := !limited || time.Until(deadline) > f.opts.Timeout
	bounded, cancel := context.WithTimeout(ctx, f.opts.Timeout)
	defer cancel()
	err := port.WithQuerySnapshot(bounded, f.store, func(ctx context.Context) error {
		var height uint64
		err := f.query(ctx, func(ctx context.Context) (err error) {
			height, err = f.store.GetLatestHeight(ctx)
			return err
		})
		// A store that has indexed no block answers at height zero.
		if err != nil && !errors.Is(err, port.ErrNotFound) {
			return fmt.Errorf("read the latest height: %w", err)
		}
		return fn(ctx, view{height: height, snapshot: f.executionMode()})
	})
	// Past the limit no answer counts, whatever the store did with it.
	if !own || ctx.Err() != nil || bounded.Err() == nil {
		return err
	}
	if err == nil {
		return fmt.Errorf("%w: %w", ErrDeadline, context.DeadlineExceeded)
	}
	return fmt.Errorf("%w: %w: %w", ErrDeadline, context.DeadlineExceeded, err)
}

// query runs one read of the store within its own time limit.
func (f *Facade) query(ctx context.Context, read func(context.Context) error) error {
	bounded, cancel := context.WithTimeout(ctx, f.opts.QueryTimeout)
	defer cancel()
	err := read(bounded)
	// The limit is this read's own unless the request's ended.
	if err != nil && ctx.Err() == nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", port.ErrQueryTimeout, context.DeadlineExceeded)
	}
	return err
}

// executionMode says that the store publishes generations, so that its read
// snapshot is one of them.
func (f *Facade) executionMode() bool {
	p, ok := f.store.(port.ExecutionSnapshotPolicy)
	return ok && p.ExecutionSnapshotsEnabled()
}

// features reads the feature states once; nil when the store keeps none, so
// that no feature counts as complete.
func (f *Facade) features(ctx context.Context) (map[string]port.FeatureState, error) {
	r, ok := f.store.(featureReader)
	if !ok {
		return nil, nil
	}
	var states map[string]port.FeatureState
	err := f.query(ctx, func(ctx context.Context) (err error) {
		states, err = r.FeatureStates(ctx)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the feature states: %w", err)
	}
	return states, nil
}
