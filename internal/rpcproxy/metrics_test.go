package rpcproxy

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type counts struct{ total, success, failed int64 }

func countsOf(p *Proxy) counts {
	m := p.GetMetrics()
	return counts{m.TotalRequests, m.SuccessfulRequests, m.FailedRequests}
}

// minedNode knows one mined transaction and answers the nonce and trace.
func minedNode(t *testing.T, broken ...string) (*fakeNode, common.Hash) {
	t.Helper()
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	tx := types.MustSignNewTx(key, types.HomesteadSigner{}, &types.LegacyTx{Gas: 21000, GasPrice: big.NewInt(1), To: &account})
	raw, err := tx.MarshalJSON()
	require.NoError(t, err)
	fields := map[string]any{}
	require.NoError(t, json.Unmarshal(raw, &fields))
	fields["blockNumber"], fields["blockHash"] = "0x1", common.Hash{1}
	mined, err := json.Marshal(fields)
	require.NoError(t, err)
	receipt, err := (&types.Receipt{TxHash: tx.Hash(), BlockNumber: big.NewInt(1), Logs: []*types.Log{}}).MarshalJSON()
	require.NoError(t, err)
	node := &fakeNode{results: map[string]string{
		"eth_getTransactionByHash":  string(mined),
		"eth_getTransactionReceipt": string(receipt),
		"eth_getTransactionCount":   `"0x1"`,
		"debug_traceTransaction":    `{"type":"CALL"}`,
	}, broken: map[string]bool{}}
	for _, method := range broken {
		node.broken[method] = true
	}
	return node, tx.Hash()
}

// TestMetricsOfLookups: each kind of lookup is counted, the latest block
// number it reads for the answer too, and a status lookup whose later call
// gets no answer counts as failed although it answers.
func TestMetricsOfLookups(t *testing.T) {
	ctx := context.Background()
	nonce := func(p *Proxy, _ common.Hash) error {
		_, err := p.GetNonce(ctx, &NonceRequest{Address: account})
		return err
	}
	code := func(p *Proxy, _ common.Hash) error {
		_, err := p.GetCode(ctx, &CodeRequest{Address: account})
		return err
	}
	balanceAt := func(p *Proxy, _ common.Hash) error {
		_, err := p.GetBalance(ctx, &BalanceRequest{Address: account, BlockNumber: big.NewInt(3)})
		return err
	}
	trace := func(p *Proxy, tx common.Hash) error {
		_, err := p.GetInternalTransactions(ctx, tx)
		return err
	}
	status := func(p *Proxy, tx common.Hash) error {
		_, err := p.GetTransactionStatus(ctx, tx)
		return err
	}
	for _, c := range []struct {
		name   string
		broken string
		run    func(*Proxy, common.Hash) error
		want   counts
	}{
		{"nonce at latest", "", nonce, counts{2, 2, 0}},
		{"code at latest", "", code, counts{2, 2, 0}},
		{"balance at a block", "", balanceAt, counts{1, 1, 0}},
		{"nonce, no block number", "eth_blockNumber", nonce, counts{2, 1, 1}},
		{"trace", "", trace, counts{1, 1, 0}},
		{"status", "", status, counts{1, 1, 0}},
		{"status, no receipt", "eth_getTransactionReceipt", status, counts{1, 0, 1}},
		{"status, no block number", "eth_blockNumber", status, counts{1, 0, 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			node, tx := minedNode(t, c.broken)
			p := newTestProxy(t, node, nil)
			require.NoError(t, c.run(p, tx))
			assert.Equal(t, c.want, countsOf(p))
		})
	}
}

// TestMetricsOfPanickingRequest: a request that panics got no answer.
func TestMetricsOfPanickingRequest(t *testing.T) {
	p := newTestProxy(t, &fakeNode{}, nil)
	p.ethClient = nil
	_, err := p.GetBalance(context.Background(), &BalanceRequest{Address: account})
	require.Error(t, err)
	assert.Equal(t, counts{1, 0, 1}, countsOf(p))
	assert.Zero(t, p.GetMetrics().ActiveWorkers)
}

// TestMetricsCountNodeRequests: each request sent to the node is counted
// once, as a success when the node answered (data, "not found" or its own
// JSON-RPC error) and as a failure when it did not. Cached answers and
// requests the proxy refuses before sending are not counted.
func TestMetricsCountNodeRequests(t *testing.T) {
	ctx := context.Background()
	balance := func(p *Proxy) error {
		_, err := p.GetBalance(ctx, &BalanceRequest{Address: account})
		return err
	}
	call := func(to common.Address) func(*Proxy) error {
		return func(p *Proxy) error {
			_, err := p.Call(ctx, ethereum.CallMsg{To: &to, Data: []byte{1, 2, 3, 4}}, nil)
			return err
		}
	}
	contractCall := func(to common.Address, method string) func(*Proxy) error {
		return func(p *Proxy) error {
			_, err := p.ContractCall(ctx, &ContractCallRequest{ContractAddress: to, MethodName: method, ABI: valueABI("uint256")})
			return err
		}
	}
	for _, c := range []struct {
		name string
		down bool // the node does not answer
		run  []func(*Proxy) error
		want counts
	}{
		{"nothing asked", false, nil, counts{}},
		{"data", false, []func(*Proxy) error{balance}, counts{2, 2, 0}}, // and the latest block number
		{"cached", false, []func(*Proxy) error{balance, balance, balance}, counts{2, 2, 0}},
		{"reverted eth_call", false, []func(*Proxy) error{call(revertingContract)}, counts{1, 1, 0}},
		{"reverted contract call", false, []func(*Proxy) error{contractCall(revertingContract, "value")}, counts{1, 1, 0}},
		{"unknown transaction", false, []func(*Proxy) error{func(p *Proxy) error {
			_, err := p.GetTransactionStatus(ctx, common.BigToHash(big.NewInt(7)))
			return err
		}}, counts{1, 1, 0}},
		{"no such method in the ABI", false, []func(*Proxy) error{contractCall(account, "absent")}, counts{}},
		{"node down", true, []func(*Proxy) error{balance, call(account)}, counts{2, 0, 2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newTestProxy(t, &fakeNode{}, nil)
			if c.down {
				p = newDownProxy(t)
			}
			for _, run := range c.run {
				_ = run(p)
			}
			assert.Equal(t, c.want, countsOf(p))
			assert.Zero(t, p.GetMetrics().ActiveWorkers)
		})
	}
}

// TestMetricsSkipRefusedRequests: a request refused by the node rate limit is
// not a node request.
func TestMetricsSkipRefusedRequests(t *testing.T) {
	cfg := DefaultConfig()
	cfg.RateLimit.RequestsPerSecond, cfg.RateLimit.BurstSize = 0.001, 1
	p := newTestProxy(t, &fakeNode{}, cfg)
	ctx := context.Background()
	_, err := p.GetBalance(ctx, &BalanceRequest{Address: account})
	require.NoError(t, err)
	_, err = p.GetCode(ctx, &CodeRequest{Address: account})
	require.ErrorIs(t, err, ErrRateLimited)
	// The admitted balance and its block number.
	assert.Equal(t, counts{2, 2, 0}, countsOf(p))
	assert.Zero(t, p.GetMetrics().QueueDepth)
}

// TestMetricsOfConcurrentRequests: callers sharing one request count as one,
// distinct requests in flight are the active ones.
func TestMetricsOfConcurrentRequests(t *testing.T) {
	node := &fakeNode{release: make(chan struct{})}
	p := newTestProxy(t, node, nil)
	// Runs before the server closes, so a failed assertion does not hang it.
	release := sync.OnceFunc(func() { close(node.release) })
	t.Cleanup(release)

	const addresses, callers = 5, 8
	var wg sync.WaitGroup
	errs := make(chan error, addresses*callers)
	for i := range addresses * callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			addr := common.BigToAddress(big.NewInt(int64(0xC000 + i%addresses)))
			_, err := p.GetBalance(context.Background(), &BalanceRequest{Address: addr})
			errs <- err
		}()
	}
	require.Eventually(t, func() bool { return p.GetMetrics().ActiveWorkers == addresses }, 5*time.Second, time.Millisecond)
	release()
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	// One balance per address and one latest block number for all.
	assert.Equal(t, counts{addresses + 1, addresses + 1, 0}, countsOf(p))
	assert.Zero(t, p.GetMetrics().ActiveWorkers)
}

// newDownProxy is a proxy whose node has stopped serving.
func newDownProxy(t *testing.T) *Proxy {
	t.Helper()
	srv := httptest.NewServer(&fakeNode{})
	rc, err := rpc.Dial(srv.URL)
	require.NoError(t, err)
	t.Cleanup(rc.Close)
	srv.Close()
	p := NewProxy(ethclient.NewClient(rc), rc, nil, DefaultConfig(), zap.NewNop())
	t.Cleanup(p.cache.Close)
	return p
}
