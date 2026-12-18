package feedelegation_test

import (
	"math/big"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/chains/capabilities/feedelegation"
	"github.com/0xmhha/indexer-go/pkg/core/model"
)

func TestNewRequiresExplicitOptions(t *testing.T) {
	_, err := feedelegation.New()
	require.ErrorIs(t, err, feedelegation.ErrMissingOption)
	_, err = feedelegation.New(feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeGasFeeCap))
	require.ErrorIs(t, err, feedelegation.ErrMissingOption, "no invalid fee payer policy")
	_, err = feedelegation.New(feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark))
	require.ErrorIs(t, err, feedelegation.ErrMissingOption, "no gas price rule")
	_, err = feedelegation.New(
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.InvalidFeePayerPolicy(99)),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeGasFeeCap),
	)
	require.Error(t, err, "unknown policy")
}

// TestRegisterOnce covers a process that links more than one profile using
// the capability: the same options register once, other options are refused
// and nothing panics.
func TestRegisterOnce(t *testing.T) {
	// The registry is process-wide and an earlier run (-count) may have
	// registered already, so compare with the state before the call.
	before := chains.IsFeeDelegationType(feedelegation.TxType)
	_, err := feedelegation.Register()
	require.ErrorIs(t, err, feedelegation.ErrMissingOption)
	require.Equal(t, before, chains.IsFeeDelegationType(feedelegation.TxType), "a failed Register registers nothing")

	opts := []feedelegation.Option{
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeGasFeeCap),
	}
	first, err := feedelegation.Register(opts...)
	require.NoError(t, err)
	require.True(t, chains.IsFeeDelegationType(feedelegation.TxType))

	require.NotPanics(t, func() {
		second, err := feedelegation.Register(opts...)
		require.NoError(t, err)
		require.Same(t, first, second)
	})

	_, err = feedelegation.Register(
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.Reject),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeGasFeeCap),
	)
	require.ErrorIs(t, err, feedelegation.ErrConflictingOptions)

	tx := &model.Transaction{Type: feedelegation.TxType, GasPrice: big.NewInt(5), GasFeeCap: big.NewInt(9), GasTipCap: big.NewInt(1)}
	require.Equal(t, big.NewInt(9), first.NoBaseFeeGasPrice(tx))
}

// TestRegisterConcurrent checks that concurrent registrations with the same
// options all receive the one registered capability.
func TestRegisterConcurrent(t *testing.T) {
	const callers = 8
	opts := []feedelegation.Option{
		feedelegation.WithInvalidFeePayerPolicy(feedelegation.AcceptAndMark),
		feedelegation.WithNoBaseFeeRule(feedelegation.NoBaseFeeGasFeeCap),
	}
	got := make([]*feedelegation.Capability, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() { got[i], errs[i] = feedelegation.Register(opts...) })
	}
	wg.Wait()
	for i := range callers {
		require.NoError(t, errs[i])
		require.Same(t, got[0], got[i])
	}
	require.True(t, chains.IsFeeDelegationType(feedelegation.TxType))
}
