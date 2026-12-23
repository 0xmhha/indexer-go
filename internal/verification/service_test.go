package verification

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/0xmhha/indexer-go/internal/verifier"
	"github.com/0xmhha/indexer-go/pkg/core/port"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var (
	testAddress  = common.HexToAddress("0x01")
	otherAddress = common.HexToAddress("0x02")
	errTest      = errors.New("broken")
)

type testStore struct {
	verified          bool
	checkErr, saveErr error
	saved             int
}

func (s *testStore) IsContractVerified(context.Context, common.Address) (bool, error) {
	return s.verified, s.checkErr
}

func (s *testStore) SetContractVerification(context.Context, *port.ContractVerification) error {
	if s.saveErr == nil {
		s.saved++
	}
	return s.saveErr
}

type testVerifier struct {
	verifier.Verifier
	result  verifier.VerificationResult
	err     error
	onEntry func()
}

func (v testVerifier) Verify(context.Context, *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	if v.onEntry != nil {
		v.onEntry()
	}
	if v.err != nil {
		return nil, v.err
	}
	return &v.result, nil
}

var succeeds = testVerifier{result: verifier.VerificationResult{Success: true}}

func newTestService(t *testing.T, store Store, v verifier.Verifier, opts Options) *Service {
	t.Helper()
	s := New(store, v, opts)
	t.Cleanup(s.Close)
	return s
}

func TestReserveRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("verified", func(t *testing.T) {
		s := newTestService(t, &testStore{verified: true}, succeeds, Options{})
		_, err := s.Reserve(ctx, testAddress)
		assert.ErrorIs(t, err, ErrAlreadyVerified)
	})
	t.Run("store failure", func(t *testing.T) {
		s := newTestService(t, &testStore{checkErr: errTest}, succeeds, Options{})
		_, err := s.Reserve(ctx, testAddress)
		var check *CheckError
		assert.ErrorAs(t, err, &check)
		assert.ErrorIs(t, err, errTest)
	})
	t.Run("pending, bound, release", func(t *testing.T) {
		s := newTestService(t, &testStore{}, succeeds, Options{MaxPending: 1})
		slot, err := s.Reserve(ctx, testAddress)
		require.NoError(t, err)
		_, err = s.Reserve(ctx, testAddress)
		assert.ErrorIs(t, err, ErrAlreadyPending)
		_, err = s.Reserve(ctx, otherAddress)
		assert.ErrorIs(t, err, ErrTooManyPending)
		slot.Release()
		slot.Release()
		next, err := s.Reserve(ctx, otherAddress)
		require.NoError(t, err)
		next.Release()
	})
	t.Run("closed", func(t *testing.T) {
		s := newTestService(t, &testStore{}, succeeds, Options{})
		s.Close()
		s.Close()
		_, err := s.Reserve(ctx, testAddress)
		assert.ErrorIs(t, err, ErrClosed)
	})
}

func TestStartGivesUpWithoutTakingAWorker(t *testing.T) {
	s := newTestService(t, &testStore{}, succeeds, Options{Workers: 1})
	first, err := s.Reserve(context.Background(), testAddress)
	require.NoError(t, err)
	second, err := s.Reserve(context.Background(), otherAddress)
	require.NoError(t, err)
	work, err := first.Start(context.Background())
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	_, err = second.Start(ctx)
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	ended := make(chan struct{})
	go func() {
		_, err := second.Start(context.Background())
		assert.ErrorIs(t, err, ErrClosed)
		second.Release()
		close(ended)
	}()
	s.Cancel()
	<-ended
	select {
	case <-work.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Cancel did not end the started slot")
	}
	first.Release()
}

func TestCompileFailuresStoreNothing(t *testing.T) {
	ctx := context.Background()
	compile := func(t *testing.T, ctx context.Context, store *testStore, v verifier.Verifier) error {
		t.Helper()
		_, err := newTestService(t, store, v, Options{}).Compile(ctx, verifier.VerificationRequest{Address: testAddress})
		assert.Zero(t, store.saved)
		return err
	}

	assert.ErrorIs(t, compile(t, ctx, &testStore{}, nil), ErrNotConfigured)

	var verifyErr *VerifyError
	err := compile(t, ctx, &testStore{}, testVerifier{err: errTest})
	assert.ErrorAs(t, err, &verifyErr)
	assert.ErrorIs(t, err, errTest)

	var mismatch *MismatchError
	err = compile(t, ctx, &testStore{}, testVerifier{})
	assert.ErrorAs(t, err, &mismatch)
	assert.EqualError(t, err, "verification failed: bytecode mismatch")
	err = compile(t, ctx, &testStore{}, testVerifier{result: verifier.VerificationResult{Error: errTest}})
	assert.EqualError(t, err, "verification failed: internal error")

	ended, cancel := context.WithCancel(ctx)
	v := succeeds
	v.onEntry = cancel
	assert.ErrorIs(t, compile(t, ended, &testStore{}, v), context.Canceled)

	assert.ErrorIs(t, compile(t, ctx, &testStore{verified: true}, succeeds), ErrAlreadyVerified)

	var check *CheckError
	assert.ErrorAs(t, compile(t, ctx, &testStore{checkErr: errTest}, succeeds), &check)

	var stored *StoreError
	assert.ErrorAs(t, compile(t, ctx, &testStore{saveErr: errTest}, succeeds), &stored)
}

func TestSyncTimeout(t *testing.T) {
	assert.Equal(t, DefaultQueueWait+DefaultCompileLimit, SyncTimeout(0))
	assert.Equal(t, DefaultQueueWait+time.Second, SyncTimeout(time.Second))
}
