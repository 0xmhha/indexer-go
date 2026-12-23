package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/internal/verifier"
)

const budgetMutation = `mutation { verifyContract(address: "` + verifiedTestAddress + `", sourceCode: "contract Foo {}", ` +
	`compilerVersion: "0.8.0", optimizationEnabled: false) { matchGrade } }`

// deadlineWriter counts the write deadlines set on a response.
type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines atomic.Int32
}

func (w *deadlineWriter) SetWriteDeadline(time.Time) error {
	w.deadlines.Add(1)
	return nil
}

// stalledStore holds the first verified check until release is closed,
// whatever its context says.
type stalledStore struct {
	*verifyStorage
	entered, release, left chan struct{}
}

func (s *stalledStore) IsContractVerified(ctx context.Context, a common.Address) (bool, error) {
	close(s.entered)
	<-s.release
	defer close(s.left)
	return s.verifyStorage.IsContractVerified(ctx, a)
}

// The executor goes on when the client leaves; a resolver must not touch the
// response of a handler that returned.
func TestVerifyContractLeavesAReturnedResponseAlone(t *testing.T) {
	store := &stalledStore{verifyStorage: newVerifyStorage(), entered: make(chan struct{}),
		release: make(chan struct{}), left: make(chan struct{})}
	service := verification.New(store, &countingVerifier{}, verification.Options{})
	t.Cleanup(service.Close)
	h, err := NewHandlerWithOptions(store, zap.NewNop(), &HandlerOptions{Verification: service})
	require.NoError(t, err)
	body, err := json.Marshal(map[string]string{"query": budgetMutation})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(string(body))).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
	response := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		h.ServeHTTP(response, request)
	}()
	<-store.entered

	cancel()
	<-returned
	close(store.release)
	<-store.left

	assert.Never(t, func() bool { return response.deadlines.Load() > 0 }, 200*time.Millisecond, 10*time.Millisecond)
}

// waitingVerifier answers when its context ends.
type waitingVerifier struct{ verifier.Verifier }

func (waitingVerifier) Verify(ctx context.Context, _ *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// A deadline the caller brought is not the time limit of the verification.
func TestVerifyContractCallersDeadlineIsNotTheLimit(t *testing.T) {
	s := newVerifySchema(t, newVerifyStorage(), waitingVerifier{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := s.verifyNow(ctx, verifier.VerificationRequest{Address: common.HexToAddress(verifiedTestAddress)})

	require.Error(t, err)
	assert.False(t, errors.As(err, new(verificationTimeoutError)), err.Error())
}

func TestVerifyContractOptimizationRuns(t *testing.T) {
	for _, tt := range []struct {
		name string
		args map[string]interface{}
		want int
	}{
		{"omitted", nil, DefaultOptimizationRuns},
		{"zero", map[string]interface{}{"optimizationRuns": 0}, 0},
		{"given", map[string]interface{}{"optimizationRuns": 7}, 7},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := newVerifyStorage()
			s := newVerifySchema(t, store, &countingVerifier{})
			params := verifyParams()
			for name, value := range tt.args {
				params.Args[name] = value
			}

			_, err := s.resolveVerifyContract(params)

			require.NoError(t, err)
			assert.Equal(t, tt.want, store.verified[common.HexToAddress(verifiedTestAddress)].OptimizationRuns)
		})
	}
}
