package app

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/verification"
	"github.com/0xmhha/indexer-go/pkg/api"
)

func TestSetVerificationBoundsTheWaitByTheCompileLimit(t *testing.T) {
	var opts api.ServerOptions
	setVerification(&opts, nil, config.VerifierConfig{MaxCompilationTime: 120})
	assert.Equal(t, verification.DefaultQueueWait+120*time.Second, opts.VerificationTimeout)
}
