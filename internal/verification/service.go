package verification

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/ethereum/go-ethereum/common"

	"github.com/0xmhha/indexer-go/internal/compiler"
	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

const (
	// DefaultMaxPending caps the verifications that are pending (queued or
	// running).
	DefaultMaxPending = 256
	// DefaultWorkers caps the verifications compiling at the same time. Each
	// one starts a solc process, so the cap stays small.
	DefaultWorkers = 2
	// DefaultCompileLimit is the compile limit SyncTimeout assumes when it is
	// given none.
	DefaultCompileLimit = 30 * time.Second
	// DefaultQueueWait is how long a caller that waits for its result is
	// given to get a worker, on top of the compile limit.
	DefaultQueueWait = 30 * time.Second

	// contractNameSeparator splits "path/to/file.sol:Name".
	contractNameSeparator = ":"
)

// SyncTimeout bounds a verification a caller waits for: the wait for a worker
// plus compileLimit (DefaultCompileLimit when not positive). A compiler
// download happens inside it.
func SyncTimeout(compileLimit time.Duration) time.Duration {
	if compileLimit <= 0 {
		compileLimit = DefaultCompileLimit
	}
	return DefaultQueueWait + compileLimit
}

// Store is what the service reads and writes.
type Store interface {
	IsContractVerified(ctx context.Context, address common.Address) (bool, error)
	SetContractVerification(ctx context.Context, verification *port.ContractVerification) error
}

// Options are the limits of a Service; a zero field takes its default.
type Options struct {
	MaxPending int
	Workers    int
}

// Service verifies the contracts of one chain store. It is safe for
// concurrent use. Close it to stop its verifications.
type Service struct {
	store    Store
	verifier verifier.Verifier // nil: Compile answers ErrNotConfigured

	maxPending int
	workers    chan struct{} // one value per compiling verification

	// ctx is cancelled by Cancel and bounds every started slot; wg counts the
	// slots not yet released.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	pending map[common.Address]struct{}
	closed  bool
}

// New returns a service over store that verifies with v, which may be nil.
func New(store Store, v verifier.Verifier, opts Options) *Service {
	if opts.MaxPending <= 0 {
		opts.MaxPending = DefaultMaxPending
	}
	if opts.Workers <= 0 {
		opts.Workers = DefaultWorkers
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		store:      store,
		verifier:   v,
		maxPending: opts.MaxPending,
		workers:    make(chan struct{}, opts.Workers),
		ctx:        ctx,
		cancel:     cancel,
		pending:    make(map[common.Address]struct{}),
	}
}

// Configured reports whether the service has a verifier.
func (s *Service) Configured() bool { return s.verifier != nil }

// Cancel refuses new verifications and cancels the running ones without
// waiting for them.
func (s *Service) Cancel() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
}

// Close cancels the verifications and waits until every slot is released. It
// is safe to call more than once.
func (s *Service) Close() {
	s.Cancel()
	s.wg.Wait()
}

// Reserve admits a verification of address: it refuses a verified contract,
// then takes the address's pending slot. The caller must release the slot. It
// returns ErrAlreadyVerified, ErrAlreadyPending, ErrTooManyPending, ErrClosed
// or a *CheckError.
func (s *Service) Reserve(ctx context.Context, address common.Address) (*Slot, error) {
	if err := s.refuseVerified(ctx, address); err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if _, ok := s.pending[address]; ok {
		return nil, ErrAlreadyPending
	}
	if len(s.pending) >= s.maxPending {
		return nil, ErrTooManyPending
	}
	s.pending[address] = struct{}{}
	s.wg.Add(1)
	return &Slot{service: s, address: address}, nil
}

// refuseVerified returns ErrAlreadyVerified for a contract with a verified
// record.
func (s *Service) refuseVerified(ctx context.Context, address common.Address) error {
	verified, err := s.store.IsContractVerified(ctx, address)
	if err != nil {
		return &CheckError{Err: err}
	}
	if verified {
		return ErrAlreadyVerified
	}
	return nil
}

// Normalize returns req with the compiler and EVM versions in the form the
// compiler takes and the record keeps. A caller applies it to what a client
// sent.
func Normalize(req verifier.VerificationRequest) verifier.VerificationRequest {
	req.CompilerVersion = compiler.NormalizeVersion(req.CompilerVersion)
	req.EVMVersion = compiler.NormalizeEVMVersion(req.EVMVersion)
	return req
}

// Compile verifies req, as Normalize returns it, and stores the record. Call it only for an address
// whose slot the caller has started, with the context Start returned: that is
// what holds the limits. Nothing is stored once ctx has ended. It returns
// ErrNotConfigured, ErrAlreadyVerified, a *VerifyError, *MismatchError,
// *CheckError or *StoreError.
func (s *Service) Compile(ctx context.Context, req verifier.VerificationRequest) (*port.ContractVerification, error) {
	if s.verifier == nil {
		return nil, ErrNotConfigured
	}
	// The verifier takes the name as given; the record keeps it without the
	// file it is in.
	name := req.ContractName[strings.LastIndex(req.ContractName, contractNameSeparator)+1:]

	result, err := s.verifier.Verify(ctx, &req)
	if err != nil {
		return nil, &VerifyError{Err: err}
	}
	if !result.Success {
		return nil, &MismatchError{Err: result.Error}
	}
	if err := ctx.Err(); err != nil {
		return nil, &VerifyError{Err: err}
	}
	// Another process may have verified the address while this one compiled;
	// the earlier record stays.
	if err := s.refuseVerified(ctx, req.Address); err != nil {
		return nil, err
	}

	record := &port.ContractVerification{
		Address:              req.Address,
		IsVerified:           true,
		Name:                 name,
		CompilerVersion:      req.CompilerVersion,
		OptimizationEnabled:  req.OptimizationEnabled,
		OptimizationRuns:     req.OptimizationRuns,
		SourceCode:           req.SourceCode,
		ABI:                  result.ABI,
		ConstructorArguments: req.ConstructorArguments,
		VerifiedAt:           time.Now(),
		LicenseType:          req.LicenseType,
		MatchGrade:           result.MatchGrade,
		EVMVersion:           result.EVMVersion,
		Immutables:           result.Immutables,
	}
	if err := s.store.SetContractVerification(ctx, record); err != nil {
		return nil, &StoreError{Err: err}
	}
	return record, nil
}
