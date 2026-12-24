package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/pkg/testchain"
)

const (
	logSelection = `{ address topics data blockNumber blockHash transactionHash transactionIndex logIndex removed
		decoded { eventName eventSignature params { name type value indexed } } }`
	transactionSelection = `{ __typename hash blockNumber blockHash transactionIndex from to contractAddress value gas
		gasPrice maxFeePerGas maxPriorityFeePerGas type input nonce v r s chainId blockTimestamp feePayer
		accessList { address storageKeys } feePayerSignatures { v r s } authorizationList { address authority }
		receipt { status gasUsed cumulativeGasUsed effectiveGasPrice contractAddress logsBloom logs { logIndex data } } }`
	blockSelection = `{ __typename number hash parentHash timestamp nonce miner difficulty totalDifficulty gasLimit
		gasUsed baseFeePerGas extraData size transactionCount txCount uncles withdrawalsRoot blobGasUsed
		excessBlobGas transactions { hash from value } }`
)

// TestSubscriptionFieldsEqualQueryFields: with payloadFormat "graphql" the
// fields of every block, transaction and log the subscriptions deliver, read
// from the outbox as live events are, equal those a query of the same object
// answers.
func TestSubscriptionFieldsEqualQueryFields(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		chain func() *testchain.Chain
	}{
		{"evm", func() *testchain.Chain { return testchain.BuildDefault().Chain }},
		{"stablenet", func() *testchain.Chain { return testchain.BuildStableNet().Chain }},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			chain := scenario.chain()
			srv := testchain.NewServer(chain)
			defer srv.Close()
			app, base := startAppWithAPI(t, srv, filepath.Join(t.TempDir(), "db"))
			defer app.Shutdown()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			require.NoError(t, app.fetcher.FetchRange(ctx, 0, chain.Head()))
			waitRelayed(t, app)
			sequences := outboxSequences(t, app)
			checkSubscriptionsAgainstQueries(t, base, len(sequences[blocksSub]), len(sequences[logsSub]))
		})
	}
}

func checkSubscriptionsAgainstQueries(t *testing.T, base string, blocks, logs int) {
	t.Helper()
	header := http.Header{}
	header.Add("Sec-WebSocket-Protocol", "graphql-transport-ws")
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/graphql/ws", header)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Minute)))
	require.NoError(t, conn.WriteJSON(map[string]any{"type": "connection_init", "payload": map[string]any{"payloadFormat": "graphql"}}))
	var ack map[string]any
	require.NoError(t, conn.ReadJSON(&ack))
	require.Equal(t, "connection_ack", ack["type"], "%v", ack)

	selections := map[string]string{"newBlock": blockSelection, "newTransaction": transactionSelection, "logs": logSelection}
	documents := map[string]string{
		"newBlock":       "subscription { newBlock " + blockSelection + " }",
		"newTransaction": "subscription { newTransaction " + transactionSelection + " }",
		"logs":           "subscription { logs(filter: {}) " + logSelection + " }",
	}
	transactions := 0
	// The blocks say how many transaction events there are.
	subscribe := func(id string) {
		require.NoError(t, conn.WriteJSON(map[string]any{"id": id, "type": "subscribe",
			"payload": map[string]any{"query": documents[id], "variables": map[string]any{"fromSequence": "1"}}}))
	}
	next := func() (string, map[string]any) {
		var m struct {
			ID      string `json:"id"`
			Type    string `json:"type"`
			Payload struct {
				Data   map[string]map[string]any `json:"data"`
				Errors []any                     `json:"errors"`
			} `json:"payload"`
		}
		var raw json.RawMessage
		require.NoError(t, conn.ReadJSON(&raw))
		require.NoError(t, json.Unmarshal(raw, &m), "%s", raw)
		require.Equal(t, "next", m.Type, "%s", raw)
		require.Empty(t, m.Payload.Errors, "%s", raw)
		require.NotNil(t, m.Payload.Data[m.ID], "%s", raw)
		return m.ID, m.Payload.Data[m.ID]
	}

	subscribe("newBlock")
	for range blocks {
		_, got := next()
		transactions += int(got["transactionCount"].(float64))
		require.Equal(t, queryObject(t, base, fmt.Sprintf(`{ o: blockByHash(hash: %q) %s }`, got["hash"], selections["newBlock"])), got)
	}
	require.Positive(t, transactions)
	subscribe("newTransaction")
	for range transactions {
		_, got := next()
		require.Equal(t, queryObject(t, base, fmt.Sprintf(`{ o: transaction(hash: %q) %s }`, got["hash"], selections["newTransaction"])), got)
	}
	subscribe("logs")
	require.Positive(t, logs)
	for range logs {
		_, got := next()
		receipt := queryObject(t, base, fmt.Sprintf(`{ o: receipt(transactionHash: %q) { logs %s } }`,
			got["transactionHash"], selections["logs"]))
		require.Contains(t, receipt["logs"], any(got))
	}
}

// queryObject returns the field "o" of a query's data.
func queryObject(t *testing.T, base, query string) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]string{"query": query})
	require.NoError(t, err)
	resp, err := http.Post(base+"/graphql", "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Data   map[string]map[string]any `json:"data"`
		Errors []any                     `json:"errors"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.Empty(t, out.Errors, "%s", query)
	return out.Data["o"]
}
