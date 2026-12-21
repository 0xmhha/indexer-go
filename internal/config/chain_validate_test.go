package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
)

// TestChainConfigValidateMessages pins the message and order of every
// check of ChainConfig.Validate (chain_validate_cases_test.go).
func TestChainConfigValidateMessages(t *testing.T) {
	for _, tc := range chainValidateCases() {
		t.Run(tc.name, func(t *testing.T) {
			c := validChainEntry()
			tc.mutate(&c)
			require.EqualError(t, c.Validate(), tc.want)
		})
	}
}

// TestChainConfigValidateFillsDefaults: a valid entry gets the detected
// adapter type and the default workers, batch size and RPC timeout; set
// values are kept.
func TestChainConfigValidateFillsDefaults(t *testing.T) {
	c := validChainEntry()
	require.NoError(t, c.Validate())
	require.Equal(t, chains.DetectName, c.AdapterType)
	require.Equal(t, 4, c.Workers)
	require.Equal(t, 100, c.BatchSize)
	require.Equal(t, 30*time.Second, c.RPCTimeout)

	c = validChainEntry()
	c.Workers, c.BatchSize, c.RPCTimeout = 3, 9, 11*time.Second
	require.NoError(t, c.Validate())
	require.Equal(t, 3, c.Workers)
	require.Equal(t, 9, c.BatchSize)
	require.Equal(t, 11*time.Second, c.RPCTimeout)
}
