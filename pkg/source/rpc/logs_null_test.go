package rpc_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/chains/evm"
	"github.com/0xmhha/indexer-go/pkg/source/rpc"
)

// TestNullLogInLogsAnswer: a null element of an eth_getLogs answer is an
// error that names it, for one block and for a range.
func TestNullLogInLogsAnswer(t *testing.T) {
	sc, chain := fakeChain(t)
	_ = sc
	// The proxy answers eth_getLogs with [null] and passes the rest on.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		resp, err := http.Post(chain.URL(), "application/json", strings.NewReader(string(body)))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		out, _ := io.ReadAll(resp.Body)
		var reqs, resps []map[string]json.RawMessage
		batch := json.Unmarshal(body, &reqs) == nil
		if batch {
			_ = json.Unmarshal(out, &resps)
		} else {
			reqs, resps = make([]map[string]json.RawMessage, 1), make([]map[string]json.RawMessage, 1)
			_ = json.Unmarshal(body, &reqs[0])
			_ = json.Unmarshal(out, &resps[0])
		}
		for _, q := range reqs {
			for _, a := range resps {
				if string(q["id"]) == string(a["id"]) && string(q["method"]) == `"eth_getLogs"` {
					a["result"] = json.RawMessage(`[null]`)
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if batch {
			_ = json.NewEncoder(w).Encode(resps)
		} else {
			_ = json.NewEncoder(w).Encode(resps[0])
		}
	}))
	t.Cleanup(proxy.Close)
	logs := rpc.NewLogs(rpc.New(dial(t, proxy.URL), evm.New("test")), []common.Address{{1}}, []common.Hash{{1}})

	for name, read := range map[string]func() error{
		"block": func() error { _, _, err := logs.BlockWithReceipts(context.Background(), 1); return err },
		"range": func() error { _, err := logs.LogsInRange(context.Background(), 1, 2); return err },
	} {
		t.Run(name, func(t *testing.T) {
			require.ErrorContains(t, read(), "logs[0] is null")
		})
	}
}
