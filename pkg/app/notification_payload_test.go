package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/chains"
	"github.com/0xmhha/indexer-go/pkg/feature"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

// payloadHook is a webhook that keeps the payload of each delivery by
// setting name (the request path).
type payloadHook struct {
	*httptest.Server
	mu  sync.Mutex
	got map[string][]notifications.EventPayload
}

func newPayloadHook(t *testing.T) *payloadHook {
	h := &payloadHook{got: map[string][]notifications.EventPayload{}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Data notifications.EventPayload `json:"data"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		h.mu.Lock()
		h.got[r.URL.Path[1:]] = append(h.got[r.URL.Path[1:]], body.Data)
		h.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *payloadHook) wait(t *testing.T, name string, n int) []notifications.EventPayload {
	t.Helper()
	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.got[name]) >= n
	}, time.Minute, 20*time.Millisecond, "%s: %d notifications", name, n)
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]notifications.EventPayload(nil), h.got[name]...)
}

func startPayloadApp(t *testing.T, srv *testchain.Server, dir string, outbox bool, features map[string]bool) (*App, *notifications.NotificationService) {
	t.Helper()
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, dir)
	cfg.API.Enabled = false
	cfg.EventBus.Outbox = outbox
	cfg.Notifications.Enabled = true
	cfg.Notifications.Webhook.Enabled = true
	cfg.Notifications.AllowPrivateDestinations = true // the hook is a local test server
	cfg.Notifications.Queue.FlushInterval = 20 * time.Millisecond
	enableTestChainFeatures(cfg)
	if features != nil {
		cfg.Features = map[string]config.FeatureConfig{}
		for name, on := range features {
			cfg.Features[name] = config.FeatureConfig{Enabled: &on}
		}
	}
	cfg.SetDefaults()
	a, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	return a, a.notificationService.(*notifications.NotificationService)
}

func payloadSetting(t *testing.T, ctx context.Context, svc *notifications.NotificationService, hook *payloadHook, name string, d notifications.Delivery, v notifications.PayloadVersion, types ...notifications.EventType) {
	t.Helper()
	_, err := svc.CreateSetting(ctx, &notifications.NotificationSetting{
		ID: name, Name: name, Type: notifications.NotificationTypeWebhook, Enabled: true,
		Delivery: d, PayloadVersion: v, EventTypes: types,
		Destination: notifications.Destination{WebhookURL: hook.URL + "/" + name},
	})
	require.NoError(t, err)
}

// TestNotificationPayloadV2SameBytesOnEveryPath: a version 2 notification
// of a fee delegation transaction (0x16) has the same data on the fast path,
// on the durable path (read from the store) and with the outbox off, with
// the chain's type and hash.
func TestNotificationPayloadV2SameBytesOnEveryPath(t *testing.T) {
	sc := testchain.BuildStableNet()
	for sc.Chain.Head() < feeDelegationBlock {
		sc.Chain.AddBlock()
	}
	blocks, receipts := stableNetLiveVectors(t)
	n := fmt.Sprint(feeDelegationBlock)
	sc.Chain.SetRawBlock(feeDelegationBlock, testchain.RawBlock{Block: blocks[n], Receipts: receipts[n]})
	profile, ok := chains.Lookup("stablenet")
	require.True(t, ok)
	features := map[string]bool{}
	for _, name := range append(feature.Defaults(), profile.Features()...) {
		features[name] = false
	}
	var recorded struct {
		Transactions []struct {
			Hash common.Hash `json:"hash"`
			Type string      `json:"type"`
		} `json:"transactions"`
	}
	require.NoError(t, json.Unmarshal(blocks[n], &recorded))
	var want common.Hash
	for _, tx := range recorded.Transactions {
		if tx.Type == "0x16" {
			want = tx.Hash
		}
	}
	require.NotZero(t, want)

	hook := newPayloadHook(t)
	data := map[string]string{} // path -> data of the 0x16 transaction
	blockData := ""
	for _, outbox := range []bool{true, false} {
		srv := testchain.NewServer(sc.Chain)
		a, svc := startPayloadApp(t, srv, filepath.Join(t.TempDir(), "db"), outbox, features)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		require.NoError(t, svc.Start(ctx))
		suffix := fmt.Sprint(outbox)
		payloadSetting(t, ctx, svc, hook, "fast"+suffix, notifications.DeliveryFast, notifications.PayloadV2, notifications.EventTypeTransaction)
		payloadSetting(t, ctx, svc, hook, "durable"+suffix, notifications.DeliveryDurable, notifications.PayloadV2, notifications.EventTypeTransaction)
		payloadSetting(t, ctx, svc, hook, "block"+suffix, notifications.DeliveryDurable, notifications.PayloadV2, notifications.EventTypeBlock)
		a.fetcher.StartRelay()
		require.NoError(t, a.fetcher.FetchRange(ctx, feeDelegationBlock, feeDelegationBlock))

		for _, name := range []string{"fast" + suffix, "durable" + suffix} {
			for _, p := range hook.wait(t, name, len(recorded.Transactions)) {
				var body struct {
					TransactionHash common.Hash     `json:"transactionHash"`
					Transaction     json.RawMessage `json:"transaction"`
					Receipt         json.RawMessage `json:"receipt"`
				}
				require.NoError(t, json.Unmarshal(p.Data, &body), "%s", p.Data)
				if body.TransactionHash == want {
					assert.Equal(t, notifications.PayloadV2, p.PayloadVersion)
					data[name] = string(p.Data)
					assert.Contains(t, string(body.Transaction), `"type":"0x16"`)
					assert.Contains(t, string(body.Transaction), `"hash":"`+want.Hex()+`"`)
					assert.Contains(t, string(body.Receipt), `"transactionHash":"`+want.Hex()+`"`)
				}
			}
		}
		p := hook.wait(t, "block"+suffix, 1)[0]
		assert.Contains(t, string(p.Data), want.Hex())
		if blockData == "" {
			blockData = string(p.Data)
		} else {
			assert.Equal(t, blockData, string(p.Data), "block body with and without the outbox")
		}
		require.NoError(t, svc.Stop(context.Background()))
		a.Shutdown()
		cancel()
		srv.Close()
	}
	require.Len(t, data, 4)
	for name, d := range data {
		assert.Equal(t, data["fasttrue"], d, name)
	}
}

// TestNotificationPayloadV2AfterReorganization: the durable path reads the
// bodies of blocks a reorganization removed from the orphan store.
func TestNotificationPayloadV2AfterReorganization(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	hook := newPayloadHook(t)
	a, svc := startPayloadApp(t, srv, filepath.Join(t.TempDir(), "db"), true, nil)
	defer a.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// The settings exist and the stream position is joined, but nothing is
	// consumed until the reorganization is indexed.
	require.NoError(t, svc.Start(ctx))
	payloadSetting(t, ctx, svc, hook, "txs", notifications.DeliveryDurable, notifications.PayloadV2, notifications.EventTypeTransaction)
	require.NoError(t, svc.Stop(ctx))

	head := sc.Chain.Head()
	require.NoError(t, a.fetcher.FetchRange(ctx, 0, head))
	height := head
	old, err := a.storage.GetBlock(ctx, height)
	require.NoError(t, err)
	for len(old.Transactions) == 0 {
		height--
		old, err = a.storage.GetBlock(ctx, height)
		require.NoError(t, err)
	}
	reorgChain(sc, height-1, int(head-height)+3)
	runUntilStored(t, ctx, a, sc.Chain.Head())
	current, err := a.storage.GetBlock(ctx, height)
	require.NoError(t, err)
	require.NotEqual(t, old.Hash, current.Hash)

	require.NoError(t, svc.Start(ctx))
	defer func() { _ = svc.Stop(context.Background()) }()
	require.Eventually(t, func() bool {
		hook.mu.Lock()
		defer hook.mu.Unlock()
		for _, p := range hook.got["txs"] {
			if p.BlockHash == old.Hash {
				return assert.ObjectsAreEqual(true, hasBody(p.Data))
			}
		}
		return false
	}, time.Minute, 20*time.Millisecond, "a transaction of a removed block is notified with its body")
}

func hasBody(data json.RawMessage) bool {
	var body struct {
		Transaction, Receipt json.RawMessage
	}
	return json.Unmarshal(data, &body) == nil && len(body.Transaction) > len("null") && len(body.Receipt) > len("null")
}

// TestNotificationPayloadVersionThroughTheAPI: GraphQL and JSON-RPC set,
// keep and read a setting's payload version and refuse an unknown one.
func TestNotificationPayloadVersionThroughTheAPI(t *testing.T) {
	sc := testchain.BuildDefault()
	srv := testchain.NewServer(sc.Chain)
	defer srv.Close()
	const key = "test-key-0123456789abcdef0123"
	cfg := config.NewConfig()
	cfg.RPC.Endpoint = srv.URL()
	cfg.RPC.Timeout = 5 * time.Second
	setTestDatabase(t, cfg, filepath.Join(t.TempDir(), "db"))
	cfg.API.Enabled = true
	cfg.API.Host = "127.0.0.1"
	cfg.API.Port = freeAPIPort(t)
	cfg.API.EnableGraphQL = true
	cfg.API.EnableJSONRPC = true
	cfg.API.Keys = map[string]string{"ops": key}
	cfg.Notifications.Enabled = true
	cfg.Notifications.Webhook.Enabled = true
	enableTestChainFeatures(cfg)
	cfg.SetDefaults()
	a, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	defer a.Shutdown()
	base := fmt.Sprintf("http://127.0.0.1:%d", cfg.API.Port)
	require.Eventually(t, func() bool {
		resp, err := http.Get(base + "/health")
		if err == nil {
			_ = resp.Body.Close()
		}
		return err == nil
	}, 10*time.Second, 10*time.Millisecond)
	post := func(path string, body any) map[string]any {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req, err := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(data))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", key)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
		return out
	}
	gql := func(query string, vars map[string]any) map[string]any {
		return post("/graphql", map[string]any{"query": query, "variables": vars})
	}
	rpc := func(method string, params map[string]any) map[string]any {
		return post("/rpc", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	}
	destination := map[string]any{"webhookURL": "https://hooks.example.com/a"}
	version := func(out map[string]any, field string) any {
		require.Empty(t, out["errors"])
		return out["data"].(map[string]any)[field].(map[string]any)["payloadVersion"]
	}

	create := `mutation($in: CreateNotificationSettingInput!) { createNotificationSetting(input: $in) { id payloadVersion } }`
	input := map[string]any{"name": "a", "type": "WEBHOOK", "eventTypes": []string{"BLOCK"}, "destination": destination}
	out := gql(create, map[string]any{"in": input})
	assert.Equal(t, "v1", version(out, "createNotificationSetting"), "v1 when unset")
	id := out["data"].(map[string]any)["createNotificationSetting"].(map[string]any)["id"].(string)

	update := `mutation($id: ID!, $in: UpdateNotificationSettingInput!) { updateNotificationSetting(id: $id, input: $in) { payloadVersion } }`
	change := func(in map[string]any) any {
		return version(gql(update, map[string]any{"id": id, "in": in}), "updateNotificationSetting")
	}
	assert.Equal(t, "v2", change(map[string]any{"payloadVersion": "v2"}))
	assert.Equal(t, "v2", change(map[string]any{"name": "b"}), "an update that leaves it out keeps it")
	assert.Equal(t, "v1", change(map[string]any{"payloadVersion": ""}), "empty is the default, as for delivery")
	assert.NotEmpty(t, gql(update, map[string]any{"id": id, "in": map[string]any{"payloadVersion": "v3"}})["errors"])

	params := map[string]any{"name": "c", "type": "webhook", "eventTypes": []string{"block"},
		"destination": destination, "payloadVersion": "v3"}
	assert.NotNil(t, rpc("notification_createSetting", params)["error"])
	params["payloadVersion"] = "v2"
	out = rpc("notification_createSetting", params)
	require.Nil(t, out["error"])
	created := out["result"].(map[string]any)
	assert.Equal(t, "v2", created["payload_version"])
	out = rpc("notification_updateSetting", map[string]any{"id": created["id"], "name": "d"})
	require.Nil(t, out["error"])
	assert.Equal(t, "v2", out["result"].(map[string]any)["payload_version"])
	out = rpc("notification_getSetting", map[string]any{"id": id})
	require.Nil(t, out["error"])
	assert.NotContains(t, out["result"], "payload_version", "a v1 setting answers as before")
}

// TestMultiChainNotificationPayloadV2: each chain reads version 2 bodies
// from its own store.
func TestMultiChainNotificationPayloadV2(t *testing.T) {
	a, b := testchain.BuildDefault(), testchain.BuildDefault()
	headA := a.Chain.Head()
	a.Chain.SetHead(0) // shown once the setting exists
	b.Chain.SetHead(0)
	aSrv, bSrv := testchain.NewServer(a.Chain), testchain.NewServer(b.Chain)
	t.Cleanup(aSrv.Close)
	t.Cleanup(bSrv.Close)
	hook := newPayloadHook(t)

	const key = "alice-key-0123456789abcdef01"
	cfg := multiChainConfig(t, filepath.Join(t.TempDir(), "db"), chainEntry("a", aSrv.URL()), chainEntry("b", bSrv.URL()))
	cfg.API.Keys = map[string]string{"alice": key}
	cfg.Notifications.Enabled = true
	cfg.Notifications.Webhook.Enabled = true
	cfg.Notifications.AllowPrivateDestinations = true // the hook is a local test server
	cfg.Notifications.Queue.FlushInterval = 20 * time.Millisecond
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- app.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		<-done
		app.Shutdown()
	})

	body, err := json.Marshal(map[string]any{
		"query": `mutation($in: CreateNotificationSettingInput!) { createNotificationSetting(input: $in) { id } }`,
		"variables": map[string]any{"in": map[string]any{"name": "a txs", "type": "WEBHOOK", "payloadVersion": "v2",
			"eventTypes": []string{"TRANSACTION"}, "destination": map[string]any{"webhookURL": hook.URL + "/a"}}},
	})
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/chains/a/graphql", cfg.API.Port), bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		defer func() { _ = resp.Body.Close() }()
		var out struct {
			Data   map[string]any `json:"data"`
			Errors []any          `json:"errors"`
		}
		return json.NewDecoder(resp.Body).Decode(&out) == nil && len(out.Errors) == 0 && out.Data["createNotificationSetting"] != nil
	}, time.Minute, 50*time.Millisecond, "setting created on chain a")

	a.Chain.SetHead(headA)
	txs := 0
	for n := uint64(1); n <= headA; n++ {
		txs += len(a.Chain.Block(n).Block.Transactions())
	}
	require.NotZero(t, txs)
	for _, p := range hook.wait(t, "a", txs) {
		assert.Equal(t, notifications.PayloadV2, p.PayloadVersion)
		assert.True(t, hasBody(p.Data), "%s", p.Data)
	}
}
