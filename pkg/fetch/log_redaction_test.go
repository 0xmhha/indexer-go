package fetch

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/pkg/core/model"
	"github.com/0xmhha/indexer-go/pkg/source"
)

// nodeURLFailure is a transport error that names the whole node URL.
func nodeURLFailure() error {
	return &url.Error{Op: "Post", URL: "http://node.invalid/hidden-path?k=hidden-query", Err: errors.New("refused")}
}

type urlFailingHead struct{ Client }

func (urlFailingHead) GetLatestBlockNumber(context.Context) (uint64, error) {
	return 0, nodeURLFailure()
}

type urlFailingSource struct{ source.Source }

func (urlFailingSource) BlockWithReceipts(context.Context, uint64) (*model.Block, []*model.Receipt, error) {
	return nil, nil, nodeURLFailure()
}

// TestNodeFailureLogsHideTheNodeURL: the live loop's logs of a failed node
// read keep only the scheme and host of the node's URL.
func TestNodeFailureLogsHideTheNodeURL(t *testing.T) {
	for _, tt := range []struct {
		name     string
		head     bool
		acquired bool
		message  string
	}{
		{"head read", true, false, "Failed to get target block number"},
		{"block read", false, false, "Failed to fetch batch"},
		{"head read of the acquisition queue", true, true, "Acquisition head read failed"},
		{"block read of the acquisition queue", false, true, "Acquisition pipeline failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newChainHarness(t, &Config{NumWorkers: 1, MaxRetries: 1, PollInterval: time.Millisecond,
				StatePrefetch: tt.acquired, AcquisitionQueue: tt.acquired}, nil)
			if tt.head {
				h.f.client = urlFailingHead{h.f.client}
			} else {
				h.f.SetSource(urlFailingSource{h.src})
			}
			core, logs := observer.New(zap.DebugLevel)
			h.f.logger = zap.New(core)

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- h.f.Run(ctx) }()
			assert.Eventually(t, func() bool { return logs.FilterMessage(tt.message).Len() > 0 }, 5*time.Second, time.Millisecond)
			cancel()
			<-done

			require.NotEmpty(t, logs.FilterMessage(tt.message).All())
			for _, entry := range logs.All() {
				line := fmt.Sprint(entry.Message, entry.ContextMap())
				assert.NotContains(t, line, "hidden-")
			}
		})
	}
}
