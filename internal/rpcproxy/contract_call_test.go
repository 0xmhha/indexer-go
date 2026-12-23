package rpcproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/core/port"
)

// wordOne is the 32-byte word 1, which several output types can decode.
var wordOne = "0x" + strings.Repeat("0", 63) + "1"

// valueABI describes a method "value" without inputs returning outputType.
func valueABI(outputType string) string {
	return `[{"type":"function","name":"value","inputs":[],"outputs":[{"name":"","type":"` +
		outputType + `"}],"stateMutability":"view"}]`
}

// storedABI is a verification store holding the same ABI for every contract.
type storedABI struct {
	port.ContractVerificationReader
	abi string
}

func (s storedABI) GetContractVerification(context.Context, common.Address) (*port.ContractVerification, error) {
	return &port.ContractVerification{IsVerified: true, ABI: s.abi}, nil
}

// abiCases are requests for one call that differ only in the ABI, with the
// decoding each must get of wordOne.
var abiCases = []struct {
	name string
	abi  string // "": the stored ABI
	want interface{}
}{
	{name: "stored", abi: "", want: "1"},
	{name: "bool", abi: valueABI("bool"), want: true},
	{name: "address", abi: valueABI("address"), want: "0x0000000000000000000000000000000000000001"},
	{name: "uint8", abi: valueABI("uint8"), want: uint8(1)},
}

func newABITestProxy(t *testing.T, node *fakeNode) *Proxy {
	t.Helper()
	node.callResult = wordOne
	p := newTestProxy(t, node, nil)
	p.storage = storedABI{abi: valueABI("uint256")}
	return p
}

func callValue(p *Proxy, abiJSON string) (*ContractCallResponse, error) {
	return p.ContractCall(context.Background(), &ContractCallRequest{
		ContractAddress: account,
		MethodName:      "value",
		Params:          json.RawMessage("[]"),
		ABI:             abiJSON,
	})
}

// TestContractCallAnswersFollowTheABI: each ABI gets its own decoding, and
// a repeated request is served from the cache.
func TestContractCallAnswersFollowTheABI(t *testing.T) {
	node := &fakeNode{}
	p := newABITestProxy(t, node)

	for range 2 {
		for _, tc := range abiCases {
			resp, err := callValue(p, tc.abi)
			require.NoError(t, err, tc.name)
			assert.Equal(t, tc.want, resp.Result, tc.name)
		}
	}
	assert.Equal(t, int64(len(abiCases)), node.count("eth_call"), "one node request per ABI")
}

// TestConcurrentContractCallsShareRequestsByABI: callers waiting at the
// same time share a node request only with callers using the same ABI.
func TestConcurrentContractCallsShareRequestsByABI(t *testing.T) {
	node := &fakeNode{release: make(chan struct{})}
	p := newABITestProxy(t, node)

	const callersPerABI = 8
	var wg sync.WaitGroup
	errs := make(chan error, callersPerABI*len(abiCases))
	for _, tc := range abiCases {
		for range callersPerABI {
			wg.Add(1)
			go func() {
				defer wg.Done()
				resp, err := callValue(p, tc.abi)
				if err == nil && resp.Result != tc.want {
					err = fmt.Errorf("%s: result %#v, want %#v", tc.name, resp.Result, tc.want)
				}
				errs <- err
			}()
		}
	}
	allSent := assert.Eventually(t, func() bool { return node.count("eth_call") == int64(len(abiCases)) },
		5*time.Second, time.Millisecond, "one node request per ABI in flight")
	time.Sleep(20 * time.Millisecond) // let the other callers join the requests
	close(node.release)
	wg.Wait()
	close(errs)
	require.True(t, allSent)
	for err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, int64(len(abiCases)), node.count("eth_call"))
}

// TestContractCallAndCallDoNotShareAnswers: ContractCall holds decoded
// responses and Call raw data, so neither reads the other's entries, also
// for a contract method named eth_call.
func TestContractCallAndCallDoNotShareAnswers(t *testing.T) {
	node := &fakeNode{}
	p := newTestProxy(t, node, nil)
	ctx := context.Background()

	_, err := p.Call(ctx, ethereum.CallMsg{To: &account, Data: []byte{0xab}}, nil)
	require.NoError(t, err)

	var resp *ContractCallResponse
	require.NotPanics(t, func() {
		resp, err = p.ContractCall(ctx, &ContractCallRequest{
			ContractAddress: account,
			MethodName:      "eth_call",
			Params:          json.RawMessage("ab@"),
			ABI:             valueABI("bool"),
		})
	})
	assert.ErrorIs(t, err, ErrMethodNotFound)
	assert.Nil(t, resp)
}

// TestContractCallsOfDifferentTargetsDoNotShareAnswers: address, method,
// parameters and block each separate the entries of both kinds of call.
func TestContractCallsOfDifferentTargetsDoNotShareAnswers(t *testing.T) {
	const abiJSON = `[
		{"type":"function","name":"a","inputs":[{"name":"v","type":"bool"}],"outputs":[],"stateMutability":"view"},
		{"type":"function","name":"b","inputs":[{"name":"v","type":"bool"}],"outputs":[],"stateMutability":"view"}]`
	other := common.HexToAddress("0x00000000000000000000000000000000000AA002")
	ctx := context.Background()

	t.Run("ContractCall", func(t *testing.T) {
		node := &fakeNode{}
		p := newTestProxy(t, node, nil)
		reqs := []ContractCallRequest{
			{ContractAddress: account, MethodName: "a", Params: json.RawMessage(`[true]`)},
			{ContractAddress: other, MethodName: "a", Params: json.RawMessage(`[true]`)},
			{ContractAddress: account, MethodName: "b", Params: json.RawMessage(`[true]`)},
			{ContractAddress: account, MethodName: "a", Params: json.RawMessage(`[false]`)},
			{ContractAddress: account, MethodName: "a", Params: json.RawMessage(`[true]`), BlockNumber: big.NewInt(7)},
			{ContractAddress: account, MethodName: "a", Params: json.RawMessage(`[true]`), BlockNumber: big.NewInt(8)},
		}
		for range 2 {
			for _, req := range reqs {
				req.ABI = abiJSON
				_, err := p.ContractCall(ctx, &req)
				require.NoError(t, err)
			}
		}
		assert.Equal(t, int64(len(reqs)), node.count("eth_call"))
	})
	t.Run("Call", func(t *testing.T) {
		node := &fakeNode{}
		p := newTestProxy(t, node, nil)
		reqs := []struct {
			to    common.Address
			data  []byte
			block *big.Int
		}{
			{to: account, data: []byte{1}},
			{to: other, data: []byte{1}},
			{to: account, data: []byte{2}},
			{to: account, data: []byte{1}, block: big.NewInt(7)},
			{to: account, data: []byte{1}, block: big.NewInt(8)},
		}
		for range 2 {
			for _, req := range reqs {
				_, err := p.Call(ctx, ethereum.CallMsg{To: &req.to, Data: req.data}, req.block)
				require.NoError(t, err)
			}
		}
		assert.Equal(t, int64(len(reqs)), node.count("eth_call"))
	})
}
