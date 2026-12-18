package app

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/config"
)

func TestStartupLogsDoNotLeakEndpointSecrets(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = "https://user:secret@rpc.example/v2/api_key_123?token=x"
	cfg.RPC.WSEndpoint = "wss://rpc.example/ws/api_key_123"

	logStartupInfo(zap.New(core), cfg, StartOptions{})

	require.NotEmpty(t, logs.All())
	for _, e := range logs.All() {
		all := e.Message
		for _, f := range e.Context {
			all += " " + f.Key + "=" + f.String + fmt.Sprint(f.Interface)
		}
		assert.NotContains(t, all, "secret")
		assert.NotContains(t, all, "api_key_123")
		assert.NotContains(t, all, "token=x")
	}
}
