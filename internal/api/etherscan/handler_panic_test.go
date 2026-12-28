package etherscan

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/verifier"
)

// panickingVerifier panics on its first verification.
type panickingVerifier struct {
	mockVerifier
	calls atomic.Int32
}

func (v *panickingVerifier) Verify(ctx context.Context, req *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	if v.calls.Add(1) == 1 {
		panic("verifier broke on this source")
	}
	return v.mockVerifier.Verify(ctx, req)
}

// TestVerificationPanicFailsTheJob: a panic while verifying fails that job
// with a fixed text and frees its place; the next verification runs.
func TestVerificationPanicFailsTheJob(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	v := &panickingVerifier{mockVerifier: mockVerifier{result: &verifier.VerificationResult{Success: true}}}
	// One job and one worker: a place that is not freed refuses the second.
	h := newHandlerWithLimits(newMockStorage(), v, zap.New(core), 1, 1)
	t.Cleanup(h.Close)
	address := common.HexToAddress("0x1234567890abcdef1234567890abcdef12345678")

	// verify submits the contract and returns how its job ended.
	verify := func() (status, message string) {
		submitted := parseResponse(t, submitVerify(h, address.Hex()))
		require.Equal(t, "1", submitted.Status, "%v", submitted.Result)
		guid := submitted.Result.(string)
		require.Eventually(t, func() bool {
			h.jobsMu.RLock()
			defer h.jobsMu.RUnlock()
			status, message = h.jobs[guid].Status, h.jobs[guid].Message
			return status != jobStatusPending
		}, 5*time.Second, time.Millisecond)
		return status, message
	}

	status, message := verify()
	assert.Equal(t, jobStatusFail, status)
	assert.Equal(t, "Verification failed: internal error", message)

	entries := logs.All()
	require.Len(t, entries, 1)
	assert.NotEmpty(t, entries[0].ContextMap()["stack"])

	status, _ = verify()
	assert.Equal(t, jobStatusPass, status)
}
