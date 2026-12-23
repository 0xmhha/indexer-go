package etherscan

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/verifier"
)

// gatedFailure fails once gate is closed, so that nothing is stored.
type gatedFailure struct {
	verifier.Verifier
	gate chan struct{}
}

func (g gatedFailure) Verify(context.Context, *verifier.VerificationRequest) (*verifier.VerificationResult, error) {
	<-g.gate
	return nil, errors.New("failed")
}

// A client that sees a job finished can submit the address again, so the
// address is free before the status changes.
func TestJobSlotIsFreeWhenTheJobIsShownFinished(t *testing.T) {
	v := gatedFailure{gate: make(chan struct{})}
	h := newHandlerWithLimits(newMockStorage(), v, zap.NewNop(), 2, 1)
	t.Cleanup(h.Close)
	var finishing atomic.Bool
	atFinish := make(chan error, 1)
	// The clock is read where the finished status is written.
	h.now = func() time.Time {
		if finishing.CompareAndSwap(true, false) {
			slot, err := h.service.Reserve(context.Background(), common.HexToAddress(jobsTestAddress))
			slot.Release()
			atFinish <- err
		}
		return time.Now()
	}
	require.Equal(t, http.StatusOK, submitVerify(h).Code)

	finishing.Store(true)
	close(v.gate)

	select {
	case err := <-atFinish:
		assert.NoError(t, err)
	case <-time.After(jobsTestWait):
		t.Fatal("the job did not finish")
	}
}
