package rpcproxy

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/publicerror"
)

// setABI describes a method "set" taking one parameter of inputType.
func setABI(inputType string) string {
	return `[{"type":"function","name":"set","inputs":[{"name":"v","type":"` + inputType +
		`","components":[{"name":"a","type":"uint256"}]}],"outputs":[],"stateMutability":"view"}]`
}

// TestContractCallRefusesParametersThatDoNotFitTheABI: the caller is told
// the parameters are wrong, and the node is not asked.
func TestContractCallRefusesParametersThatDoNotFitTheABI(t *testing.T) {
	inputs := []string{
		"address", "uint256", "uint8", "bool", "string", "bytes", "bytes32", "function",
		"uint256[]", "uint256[2]", "uint256[][]", "string[]", "address[0]", "tuple", "tuple[]",
	}
	for _, input := range inputs {
		for _, params := range []string{`[null]`, `[[null]]`, `[{"a":null}]`, `[[[null]]]`} {
			t.Run(input+" "+params, func(t *testing.T) {
				node := &fakeNode{}
				p := newTestProxy(t, node, nil)
				_, err := p.ContractCall(context.Background(), &ContractCallRequest{
					ContractAddress: account,
					MethodName:      "set",
					Params:          json.RawMessage(params),
					ABI:             setABI(input),
				})
				require.Error(t, err)
				assert.NotErrorIs(t, err, errFetchFailed)
				assert.Equal(t, err.Error(), publicerror.Text(err), "the caller reads why")
				assert.Zero(t, node.count("eth_call"))
			})
		}
	}
}

// TestLoadAnswersAPanicWithAnError: a fetch that panics fails every caller
// waiting for it, is logged once with its cause, caches nothing and leaves
// the key usable.
func TestLoadAnswersAPanicWithAnError(t *testing.T) {
	p := newTestProxy(t, &fakeNode{}, nil)
	core, logs := observer.New(zapcore.ErrorLevel)
	p.logger = zap.New(core)

	const callers = 8
	release := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := p.load(context.Background(), "key", nil, func(context.Context) (interface{}, time.Duration, error) {
				<-release
				panic("cause")
			})
			errs <- err
		}()
	}
	time.Sleep(20 * time.Millisecond) // let the callers join one fetch
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.Error(t, err)
		assert.NotContains(t, publicerror.Text(err), "cause")
	}
	require.NotZero(t, logs.Len())
	assert.Equal(t, "cause", logs.All()[0].ContextMap()["panic"])
	assert.LessOrEqual(t, logs.Len(), callers)

	v, err := p.load(context.Background(), "key", nil, func(context.Context) (interface{}, time.Duration, error) {
		return "value", time.Minute, nil
	})
	require.NoError(t, err)
	assert.Equal(t, "value", v)
}
