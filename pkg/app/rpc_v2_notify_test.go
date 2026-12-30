package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/config"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc/schematest"
	"github.com/0xmhha/indexer-go/pkg/testchain"
)

var notifyKeys = map[string]string{
	"alice": "alice-key-0123456789abcdef01", "bob": "bob-key-0123456789abcdef0123",
	"ops": "ops-key-0123456789abcdef0123", "reader": "reader-key-0123456789abcdef01",
}

// The values no answer may hold.
const (
	secretWebhook = "whsec-4f1c-never-answered"
	secretSlack   = "T000/B000/slack-token-never-answered"
	secretHeader  = "Bearer header-token-never-answered"
	// The path and query of a webhook URL may carry a token.
	secretPath  = "path-token-never-answered"
	secretQuery = "query-token-never-answered"
)

type notifyAnswer struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

// notifyClient calls /rpc/v2 (or another path) and checks that no answer
// holds a secret and that each result matches the served document.
type notifyClient struct {
	t        *testing.T
	router   http.Handler
	path     string
	document *schematest.Document
	answered map[string]bool
}

func (c *notifyClient) call(who, method string, params any) notifyAnswer {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	require.NoError(c.t, err)
	req := httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if who != "" {
		req.Header.Set("X-API-Key", notifyKeys[who])
	}
	rec := httptest.NewRecorder()
	c.router.ServeHTTP(rec, req)
	out, err := io.ReadAll(rec.Body)
	require.NoError(c.t, err)
	for _, secret := range []string{secretWebhook, secretSlack, "slack-token", secretHeader, "header-token", secretPath, secretQuery} {
		assert.NotContains(c.t, string(out), secret, "%s answers a secret", method)
	}
	var answer notifyAnswer
	require.NoError(c.t, json.Unmarshal(out, &answer), string(out))
	return answer
}

// result is the result of a call that must succeed, decoded into into.
func (c *notifyClient) result(who, method string, params, into any) json.RawMessage {
	c.t.Helper()
	answer := c.call(who, method, params)
	require.Nil(c.t, answer.Error, "%s %v: %+v", method, params, answer.Error)
	assert.Empty(c.t, c.document.CheckResult(method, answer.Result), "%s %s", method, answer.Result)
	if string(answer.Result) != "null" {
		c.answered[method] = true
	}
	if into != nil {
		require.NoError(c.t, json.Unmarshal(answer.Result, into), string(answer.Result))
	}
	return answer.Result
}

func (c *notifyClient) refused(who, method string, params any, code int) notifyAnswer {
	c.t.Helper()
	answer := c.call(who, method, params)
	require.NotNil(c.t, answer.Error, "%s %v answered %s", method, params, answer.Result)
	assert.Equal(c.t, code, answer.Error.Code, "%s %v: %s %s", method, params, answer.Error.Message, answer.Error.Data)
	return answer
}

func newNotifyApp(t *testing.T, edit func(*config.Config), logger ...*zap.Logger) (*App, *notifyClient) {
	t.Helper()
	logger = append(logger, zap.NewNop())
	srv := testchain.NewServer(testchain.BuildDefault().Chain)
	t.Cleanup(srv.Close)
	cfg := versionConfig(t, srv.URL(), filepath.Join(t.TempDir(), "db"))
	cfg.API.RateLimit.Enabled = false
	cfg.API.Keys = notifyKeys
	cfg.API.KeyScopes = map[string][]string{"reader": {"agent_read"}}
	cfg.Notifications.Enabled = true
	cfg.Notifications.OperatorLabels = []string{"ops"}
	cfg.Notifications.AllowPrivateDestinations = true
	cfg.Notifications.Webhook.Enabled = true
	cfg.Notifications.Slack.Enabled = true
	if edit != nil {
		edit(cfg)
	}
	cfg.SetDefaults()
	app, err := NewApp(cfg, logger[0], false, "")
	require.NoError(t, err)
	t.Cleanup(app.Shutdown)
	client := &notifyClient{t: t, router: app.apiServer.Router(), path: "/rpc/v2", answered: map[string]bool{}}
	discovered := client.call("", "rpc.discover", nil)
	require.Nil(t, discovered.Error)
	client.document, err = schematest.Load(discovered.Result)
	require.NoError(t, err)
	return app, client
}

// notifyStore writes notification data as the service stores it.
func notifyStore(t *testing.T, app *App) *notifications.PebbleStorage {
	t.Helper()
	kv, ok := app.storage.(notifications.KeyValueStore)
	require.True(t, ok)
	return notifications.NewPebbleStorage(kv)
}

var notifyMethods = []string{
	"notify_listSettings", "notify_getSetting", "notify_createSetting", "notify_updateSetting",
	"notify_deleteSetting", "notify_listNotifications", "notify_getNotification", "notify_getStats",
	"notify_listDeliveryHistory", "notify_testSetting", "notify_retryNotification",
	"notify_cancelNotification", "notify_checkExpressions",
}

type v2Setting struct {
	PayloadVersion string   `json:"payloadVersion"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Channels       []string `json:"channels"`
	Enabled        bool     `json:"enabled"`
	CreatedAt      string   `json:"createdAt"`
	EventTypes     []string `json:"eventTypes"`
	Owner          string   `json:"owner"`
	Condition      *string  `json:"condition"`
	Delivery       string   `json:"delivery"`
	Destination    struct {
		WebhookURL         *string  `json:"webhookURL"`
		HasWebhookURL      bool     `json:"hasWebhookURL"`
		WebhookOrigin      *string  `json:"webhookOrigin"`
		HasWebhookSecret   bool     `json:"hasWebhookSecret"`
		WebhookHeaderNames []string `json:"webhookHeaderNames"`
		EmailTo            []string `json:"emailTo"`
		EmailCC            []string `json:"emailCC"`
		HasSlackWebhookURL bool     `json:"hasSlackWebhookURL"`
		SlackWebhookOrigin *string  `json:"slackWebhookOrigin"`
		SlackChannel       *string  `json:"slackChannel"`
	} `json:"destination"`
	Filter *struct {
		Addresses []string   `json:"addresses"`
		Topics    [][]string `json:"topics"`
		MinValue  *string    `json:"minValue"`
	} `json:"filter"`
}

// TestV2Notify calls the thirteen notify_* methods of JSON-RPC version 2
// through the served API, checks every answer against the served document
// and that no secret is in any answer.
func TestV2Notify(t *testing.T) {
	// The destination echoes what it was sent in its answer.
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/services/") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("no_service " + r.URL.Path))
			return
		}
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
		}
		_, _ = w.Write([]byte(r.Header.Get("Authorization")))
	}))
	defer hook.Close()
	app, c := newNotifyApp(t, nil)
	store := notifyStore(t, app)
	ctx := context.Background()

	var served []string
	for _, m := range c.document.Methods() {
		if strings.HasPrefix(m, "notify_") {
			served = append(served, m)
		}
	}
	require.ElementsMatch(t, notifyMethods, served)

	address := "0x1234567890123456789012345678901234567890"
	create := map[string]any{
		"name": "hook", "type": "webhook", "eventTypes": []string{"transaction"}, "channels": []string{"slack"},
		"condition": "true", "filter": map[string]any{"addresses": []string{address}, "minValue": "0xff",
			"topics": []any{nil, []string{}}},
		"destination": map[string]any{"webhookURL": hook.URL + "/ok/" + secretPath + "?t=" + secretQuery, "webhookSecret": secretWebhook,
			"slackWebhookURL": hook.URL + "/services/" + secretSlack, "slackChannel": "#ops"},
	}
	var created v2Setting
	c.result("alice", "notify_createSetting", create, &created)
	assert.Equal(t, "alice", created.Owner)
	assert.Equal(t, "durable", created.Delivery)
	assert.True(t, created.Destination.HasWebhookSecret)
	assert.True(t, created.Destination.HasSlackWebhookURL)
	require.NotNil(t, created.Destination.SlackWebhookOrigin)
	assert.Equal(t, hook.URL, *created.Destination.SlackWebhookOrigin)
	assert.Nil(t, created.Destination.WebhookURL, "the URL is not a member")
	assert.True(t, created.Destination.HasWebhookURL)
	if assert.NotNil(t, created.Destination.WebhookOrigin) {
		assert.Equal(t, hook.URL, *created.Destination.WebhookOrigin)
	}
	assert.Equal(t, "v2", created.PayloadVersion, "version 2 creates version 2 payloads")
	require.NotNil(t, created.Filter)
	assert.Equal(t, "0xff", *created.Filter.MinValue)
	assert.Len(t, created.Filter.Topics, 2)
	_, err := time.Parse(time.RFC3339, created.CreatedAt)
	assert.NoError(t, err)
	assert.True(t, strings.HasSuffix(created.CreatedAt, "Z"), created.CreatedAt)
	id := created.ID

	stored, err := store.GetSetting(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "255", *stored.Filter.MinValue, "stored as version 1 reads it")
	// Members no version 2 param sets: an update must keep them.
	stored.Destination.WebhookHeaders = map[string]string{"Authorization": secretHeader}
	stored.Destination.EmailCC = []string{"cc@example.com"}
	require.NoError(t, store.SaveSetting(ctx, stored))

	var got v2Setting
	c.result("alice", "notify_getSetting", map[string]any{"id": id}, &got)
	assert.Equal(t, []string{"Authorization"}, got.Destination.WebhookHeaderNames)
	assert.Equal(t, []string{"cc@example.com"}, got.Destination.EmailCC)
	assert.Equal(t, []string{"slack"}, got.Channels)

	update := func(members map[string]any) *notifications.NotificationSetting {
		t.Helper()
		members["id"] = id
		c.result("alice", "notify_updateSetting", members, &got)
		st, err := store.GetSetting(ctx, id)
		require.NoError(t, err)
		return st
	}
	// Absent and null keep everything.
	st := update(map[string]any{})
	for _, members := range []map[string]any{{}, {"name": nil, "enabled": nil, "delivery": nil, "condition": nil,
		"payload": nil, "channels": nil, "eventTypes": nil, "filter": nil, "destination": nil},
		{"destination": map[string]any{"webhookURL": nil, "webhookSecret": nil, "slackWebhookURL": nil}},
		{"destination": map[string]any{}}} {
		after := update(members)
		assert.Equal(t, st.Destination, after.Destination, "%v", members)
		assert.Equal(t, st.Filter, after.Filter)
		assert.Equal(t, st.Condition, after.Condition)
		assert.Equal(t, st.Channels, after.Channels)
		assert.Equal(t, st.EventTypes, after.EventTypes)
		assert.True(t, after.Enabled)
	}
	// A member of destination changes that member only.
	after := update(map[string]any{"name": "renamed", "destination": map[string]any{"slackChannel": "#new"}})
	assert.Equal(t, "renamed", after.Name)
	assert.Equal(t, "#new", after.Destination.SlackChannel)
	assert.Equal(t, secretWebhook, after.Destination.WebhookSecret)
	assert.Equal(t, st.Destination.SlackWebhookURL, after.Destination.SlackWebhookURL)
	assert.Equal(t, st.Destination.WebhookHeaders, after.Destination.WebhookHeaders)
	// "" removes; a filter replaces the whole filter.
	after = update(map[string]any{"condition": "", "delivery": "", "filter": map[string]any{},
		"destination": map[string]any{"slackChannel": "", "webhookSecret": ""}})
	assert.Empty(t, after.Condition)
	assert.Empty(t, after.Destination.WebhookSecret)
	assert.Empty(t, after.Destination.SlackChannel)
	assert.Nil(t, got.Condition)
	assert.False(t, got.Destination.HasWebhookSecret)
	assert.Nil(t, got.Filter, "an empty filter is no filter")
	assert.Nil(t, after.Filter)
	after = update(map[string]any{"channels": []string{}, "destination": map[string]any{
		"webhookSecret": secretWebhook, "slackWebhookURL": ""}})
	assert.Empty(t, after.Channels)
	assert.False(t, got.Destination.HasSlackWebhookURL)
	assert.Nil(t, got.Destination.SlackWebhookOrigin)
	after = update(map[string]any{"channels": []string{"slack"}, "destination": map[string]any{
		"slackWebhookURL": hook.URL + "/services/" + secretSlack}})
	assert.NotEmpty(t, after.Destination.SlackWebhookURL)

	// A changed webhook URL takes nothing stored along unasked. The setting
	// holds headers, which version 2 cannot set.
	urlUpdate := func(who string, members map[string]any) notifyAnswer {
		t.Helper()
		return c.refused(who, "notify_updateSetting",
			map[string]any{"id": id, "destination": members}, jsonrpc.InvalidParams)
	}
	moved := hook.URL + "/moved"
	for _, who := range []string{"alice", "ops"} {
		a := urlUpdate(who, map[string]any{"webhookURL": moved, "webhookSecret": secretWebhook})
		assert.Equal(t, "invalid params", a.Error.Message)
		assert.Contains(t, string(a.Error.Data), "create a new setting")
	}
	current, err := store.GetSetting(ctx, id)
	require.NoError(t, err)
	same := update(map[string]any{"destination": map[string]any{"webhookURL": current.Destination.WebhookURL}})
	assert.Equal(t, current.Destination, same.Destination, "the same URL changes nothing")
	// Without headers the update says what becomes of the secret.
	same.Destination.WebhookHeaders = nil
	require.NoError(t, store.SaveSetting(ctx, same))
	for _, members := range []map[string]any{{"webhookURL": moved}, {"webhookURL": moved, "webhookSecret": nil}} {
		a := urlUpdate("alice", members)
		assert.Contains(t, string(a.Error.Data), "webhookSecret")
	}
	after = update(map[string]any{"destination": map[string]any{"webhookURL": moved, "webhookSecret": ""}})
	assert.Equal(t, moved, after.Destination.WebhookURL)
	assert.Empty(t, after.Destination.WebhookSecret)
	after = update(map[string]any{"destination": map[string]any{"webhookURL": moved + "2"}})
	assert.Equal(t, moved+"2", after.Destination.WebhookURL, "no secret is stored")
	update(map[string]any{"destination": map[string]any{"webhookSecret": secretWebhook}})
	after = update(map[string]any{"destination": map[string]any{"webhookURL": hook.URL + "/ok",
		"webhookSecret": secretWebhook}})
	assert.Equal(t, secretWebhook, after.Destination.WebhookSecret)
	after.Destination.WebhookHeaders = map[string]string{"Authorization": secretHeader}
	require.NoError(t, store.SaveSetting(ctx, after))

	// Test sends: the webhook succeeds, the Slack channel fails with an
	// answer that echoes its URL.
	var tested struct {
		Success    bool    `json:"success"`
		StatusCode *int    `json:"statusCode"`
		Error      *string `json:"error"`
	}
	c.result("alice", "notify_testSetting", map[string]any{"id": id}, &tested)
	assert.False(t, tested.Success)
	require.NotNil(t, tested.StatusCode)
	assert.Equal(t, http.StatusNotFound, *tested.StatusCode)
	require.NotNil(t, tested.Error)
	assert.Equal(t, "slack returned status 404", *tested.Error)

	// An unanswered request is a result, not a failure of the server.
	var dead v2Setting
	c.result("alice", "notify_createSetting", map[string]any{"name": "dead", "type": "webhook", "eventTypes": []string{"block"},
		"destination": map[string]any{"webhookURL": "http://127.0.0.1:1/" + "x"}}, &dead)
	c.result("alice", "notify_testSetting", map[string]any{"id": dead.ID}, &tested)
	assert.False(t, tested.Success)
	assert.Nil(t, tested.StatusCode)

	// A refusal that quotes the caller's URL reduces it.
	refusal := c.refused("alice", "notify_createSetting", map[string]any{"name": "bad", "type": "slack",
		"eventTypes": []string{"block"}, "destination": map[string]any{
			"slackWebhookURL": "http://host.example:port/" + secretSlack}}, jsonrpc.InvalidParams)
	assert.NotContains(t, string(refusal.Error.Data), "token")
	assert.Equal(t, "invalid params", refusal.Error.Message)

	// A notification with its history, its error text holding what stored
	// texts may hold.
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	next := at.Add(time.Minute)
	n := &notifications.Notification{
		ID: "n-1", SettingID: id, Type: notifications.NotificationTypeSlack, EventType: notifications.EventTypeBlock,
		Status: notifications.DeliveryStatusRetrying, RetryCount: 2, CreatedAt: at, NextRetry: &next,
		Error: "slack returned status 404: no_service /services/" + secretSlack,
		Payload: &notifications.EventPayload{ChainID: 8, BlockNumber: 255, Timestamp: at, EventType: notifications.EventTypeBlock,
			Data: json.RawMessage(`{"n":1}`), Decoded: map[string]string{"a": "1"}, Result: json.RawMessage(`"r"`)},
	}
	require.NoError(t, store.SaveNotification(ctx, n))
	for attempt := 1; attempt <= 3; attempt++ {
		require.NoError(t, store.SaveDeliveryHistory(ctx, &notifications.DeliveryHistory{
			NotificationID: n.ID, SettingID: id, Attempt: attempt, Timestamp: at,
			Result: &notifications.DeliveryResult{StatusCode: 404, DeliveredAt: at, Duration: 7,
				ResponseBody: secretHeader,
				Error:        `failed to create request: parse "http://h.example/services/` + secretSlack + `": bad`},
		}))
	}
	require.NoError(t, store.IncrementStats(ctx, id, true, 10))

	var one struct {
		Status         string  `json:"status"`
		FailedAttempts int     `json:"failedAttempts"`
		NextRetryAt    *string `json:"nextRetryAt"`
		CreatedAt      string  `json:"createdAt"`
		SentAt         *string `json:"sentAt"`
		Error          *string `json:"error"`
		Payload        struct {
			ChainID     *string         `json:"chainId"`
			BlockNumber string          `json:"blockNumber"`
			Data        json.RawMessage `json:"data"`
		} `json:"payload"`
	}
	c.result("alice", "notify_getNotification", map[string]any{"id": n.ID}, &one)
	assert.Equal(t, "retrying", one.Status)
	assert.Equal(t, 2, one.FailedAttempts)
	assert.Equal(t, "2026-01-02T02:04:05Z", one.CreatedAt)
	require.NotNil(t, one.NextRetryAt)
	assert.Nil(t, one.SentAt)
	assert.Equal(t, "0xff", one.Payload.BlockNumber)
	require.NotNil(t, one.Payload.ChainID)
	assert.Equal(t, "0x8", *one.Payload.ChainID)
	assert.JSONEq(t, `{"n":1}`, string(one.Payload.Data))

	bare := &notifications.Notification{ID: "n-2", SettingID: dead.ID, Type: notifications.NotificationTypeWebhook,
		EventType: notifications.EventTypeBlock, Status: notifications.DeliveryStatusSent, CreatedAt: at,
		Payload: &notifications.EventPayload{EventType: notifications.EventTypeBlock}}
	require.NoError(t, store.SaveNotification(ctx, bare))
	raw := c.result("alice", "notify_getNotification", map[string]any{"id": bare.ID}, nil)
	var members struct {
		Payload map[string]json.RawMessage `json:"payload"`
	}
	require.NoError(t, json.Unmarshal(raw, &members))
	for _, name := range []string{"chainId", "decoded"} {
		assert.Equal(t, "null", string(members.Payload[name]), name)
	}

	var history struct {
		Attempts []struct {
			Attempt    int     `json:"attempt"`
			DurationMs *int    `json:"durationMs"`
			Error      *string `json:"error"`
		} `json:"attempts"`
		NextCursor *string `json:"nextCursor"`
	}
	c.result("alice", "notify_listDeliveryHistory", map[string]any{"notificationId": n.ID, "limit": 2}, &history)
	require.Len(t, history.Attempts, 2)
	require.NotNil(t, history.NextCursor)
	assert.Equal(t, 7, *history.Attempts[0].DurationMs)
	assert.Equal(t, `failed to create request: parse "http://h.example": bad`, *history.Attempts[0].Error)
	c.result("alice", "notify_listDeliveryHistory", map[string]any{"notificationId": n.ID, "limit": 2,
		"after": *history.NextCursor}, &history)
	require.Len(t, history.Attempts, 1)
	assert.Equal(t, 3, history.Attempts[0].Attempt)
	assert.Nil(t, history.NextCursor)

	var stats struct {
		TotalSent          int      `json:"totalSent"`
		SuccessRatePercent *float64 `json:"successRatePercent"`
		LastSentAt         *string  `json:"lastSentAt"`
	}
	raw = c.result("alice", "notify_getStats", map[string]any{"settingId": id}, &stats)
	assert.NotContains(t, string(raw), "averageDeliveryMs")
	assert.Equal(t, 1, stats.TotalSent)
	require.NotNil(t, stats.SuccessRatePercent)
	assert.InDelta(t, 100, *stats.SuccessRatePercent, 0.01)
	assert.NotNil(t, stats.LastSentAt)
	c.result("alice", "notify_getStats", map[string]any{"settingId": dead.ID}, &stats)
	assert.Nil(t, stats.SuccessRatePercent, "nothing delivered or failed")

	var page struct {
		Notifications []struct {
			ID string `json:"id"`
		} `json:"notifications"`
		NextCursor *string `json:"nextCursor"`
	}
	c.result("alice", "notify_listNotifications", map[string]any{"settingId": id}, &page)
	require.Len(t, page.Notifications, 1)
	assert.Nil(t, page.NextCursor)
	for _, params := range []any{nil, map[string]any{}, map[string]any{"settingId": nil}} {
		c.refused("alice", "notify_listNotifications", params, jsonrpc.InvalidParams)
	}
	c.result("ops", "notify_listNotifications", map[string]any{"settingId": "absent"}, &page)
	assert.Empty(t, page.Notifications)

	// Cancel and retry answer the notification, and only in the states they
	// change.
	var changed struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	for _, step := range []struct {
		method, from, to string
	}{
		{"notify_cancelNotification", "retrying", "cancelled"},
		{"notify_retryNotification", "cancelled", "pending"},
		{"notify_cancelNotification", "pending", "cancelled"},
		{"notify_retryNotification", "failed", "pending"},
		{"notify_retryNotification", "sent", ""},
		{"notify_retryNotification", "pending", ""},
		{"notify_retryNotification", "retrying", ""},
		{"notify_cancelNotification", "sent", ""},
		{"notify_cancelNotification", "failed", ""},
		{"notify_cancelNotification", "cancelled", ""},
	} {
		n.Status = notifications.DeliveryStatus(step.from)
		require.NoError(t, store.UpdateNotification(ctx, n))
		if step.to == "" {
			a := c.refused("alice", step.method, map[string]any{"id": n.ID}, jsonrpc.InvalidParams)
			assert.Contains(t, string(a.Error.Data), step.from, step.method)
			continue
		}
		c.result("alice", step.method, map[string]any{"id": n.ID}, &changed)
		assert.Equal(t, n.ID, changed.ID)
		assert.Equal(t, step.to, changed.Status, "%s of a %s one", step.method, step.from)
	}

	// Another key sees nothing of it; an operator sees and changes it.
	for _, m := range []struct {
		method string
		params map[string]any
	}{
		{"notify_getSetting", map[string]any{"id": id}},
		{"notify_getStats", map[string]any{"settingId": id}},
		{"notify_getNotification", map[string]any{"id": n.ID}},
	} {
		assert.Equal(t, "null", string(c.result("bob", m.method, m.params, nil)), m.method)
		assert.NotEqual(t, "null", string(c.result("ops", m.method, m.params, nil)), m.method)
	}
	var settings struct {
		Settings   []v2Setting `json:"settings"`
		NextCursor *string     `json:"nextCursor"`
	}
	c.result("bob", "notify_listSettings", nil, &settings)
	assert.Empty(t, settings.Settings)
	c.result("ops", "notify_listSettings", map[string]any{"types": []string{"slack"}, "enabled": true}, &settings)
	require.Len(t, settings.Settings, 1)
	assert.Equal(t, id, settings.Settings[0].ID)
	c.result("bob", "notify_listNotifications", map[string]any{"settingId": id}, &page)
	assert.Empty(t, page.Notifications)
	c.result("ops", "notify_listNotifications", map[string]any{"settingId": id}, &page)
	assert.Len(t, page.Notifications, 1)
	c.result("bob", "notify_listDeliveryHistory", map[string]any{"notificationId": n.ID}, &history)
	assert.Empty(t, history.Attempts)
	for _, m := range []string{"notify_updateSetting", "notify_deleteSetting", "notify_testSetting"} {
		a := c.refused("bob", m, map[string]any{"id": id}, jsonrpc.InvalidParams)
		assert.Equal(t, "invalid params", a.Error.Message, m)
		assert.JSONEq(t, `"setting not found"`, string(a.Error.Data), m)
		c.refused("alice", m, map[string]any{"id": "absent"}, jsonrpc.InvalidParams)
		c.refused("ops", m, map[string]any{"id": "absent"}, jsonrpc.InvalidParams)
	}
	for _, m := range []string{"notify_retryNotification", "notify_cancelNotification"} {
		a := c.refused("bob", m, map[string]any{"id": n.ID}, jsonrpc.InvalidParams)
		assert.Equal(t, "invalid params", a.Error.Message, m)
		assert.JSONEq(t, `"notification not found"`, string(a.Error.Data), m)
		c.refused("ops", m, map[string]any{"id": "absent"}, jsonrpc.InvalidParams)
	}
	c.result("ops", "notify_updateSetting", map[string]any{"id": id, "enabled": false}, &got)
	assert.Equal(t, "alice", got.Owner)
	assert.False(t, got.Enabled)

	// checkExpressions evaluates as version 1.
	var checked struct {
		Valid  bool            `json:"valid"`
		Notify *bool           `json:"notify"`
		Result json.RawMessage `json:"result"`
		Error  *string         `json:"error"`
	}
	c.result("alice", "notify_checkExpressions", map[string]any{"condition": "block.number == 16u",
		"payload":     "tx.value",
		"transaction": map[string]any{"from": address, "value": "0x100"},
		"block":       map[string]any{"number": "0x10", "timestamp": "0x1"}}, &checked)
	assert.True(t, checked.Valid)
	if checked.Error != nil {
		t.Log(*checked.Error)
	}
	require.NotNil(t, checked.Notify)
	assert.True(t, *checked.Notify)
	assert.Contains(t, string(checked.Result), "256")
	c.result("alice", "notify_checkExpressions", map[string]any{"condition": "nonsense("}, &checked)
	assert.False(t, checked.Valid)
	require.NotNil(t, checked.Error)
	assert.Nil(t, checked.Notify, "no sample was given")
	c.result("alice", "notify_checkExpressions", map[string]any{"condition": "true",
		"block": map[string]any{"number": "0x1"}}, &checked)
	assert.Nil(t, checked.Notify, "a block alone is no sample")
	c.result("alice", "notify_checkExpressions", map[string]any{"log": map[string]any{"address": address,
		"logIndex": "0x1", "data": "0x", "topics": nil, "transactionHash": nil}, "block": nil}, &checked)
	require.NotNil(t, checked.Notify)
	assert.True(t, *checked.Notify)

	// Refusals.
	base := func(members map[string]any) map[string]any {
		out := map[string]any{"name": "x", "type": "webhook", "eventTypes": []string{"block"},
			"destination": map[string]any{"webhookURL": hook.URL}}
		for k, v := range members {
			out[k] = v
		}
		return out
	}
	for name, refusal := range map[string]struct {
		method string
		params any
	}{
		"unknown type":           {"notify_createSetting", base(map[string]any{"type": "pager"})},
		"no destination":         {"notify_createSetting", base(map[string]any{"destination": nil})},
		"bad condition":          {"notify_createSetting", base(map[string]any{"condition": "("})},
		"bad delivery":           {"notify_createSetting", base(map[string]any{"delivery": "soon"})},
		"no name":                {"notify_createSetting", base(map[string]any{"name": ""})},
		"no event types":         {"notify_createSetting", base(map[string]any{"eventTypes": []string{}})},
		"decimal minValue":       {"notify_createSetting", base(map[string]any{"filter": map[string]any{"minValue": "1"}})},
		"short address":          {"notify_createSetting", base(map[string]any{"filter": map[string]any{"addresses": []string{"0x12"}}})},
		"unknown member":         {"notify_createSetting", base(map[string]any{"destination": map[string]any{"webhookSecrt": "a"}})},
		"by position":            {"notify_getSetting", []any{id}},
		"empty name":             {"notify_updateSetting", map[string]any{"id": id, "name": ""}},
		"no events left":         {"notify_updateSetting", map[string]any{"id": id, "eventTypes": []string{}}},
		"required URL removed":   {"notify_updateSetting", map[string]any{"id": id, "destination": map[string]any{"webhookURL": ""}}},
		"type change":            {"notify_updateSetting", map[string]any{"id": id, "type": "email"}},
		"no id":                  {"notify_getSetting", map[string]any{}},
		"empty id":               {"notify_getSetting", map[string]any{"id": ""}},
		"limit 0":                {"notify_listSettings", map[string]any{"limit": 0}},
		"limit 101":              {"notify_listNotifications", map[string]any{"limit": 101}},
		"offset":                 {"notify_listSettings", map[string]any{"offset": 1}},
		"settings cursor":        {"notify_listSettings", map[string]any{"after": "!"}},
		"notifications cursor":   {"notify_listNotifications", map[string]any{"after": "eHg"}},
		"history cursor":         {"notify_listDeliveryHistory", map[string]any{"notificationId": n.ID, "after": "eHg"}},
		"history cursor, absent": {"notify_listDeliveryHistory", map[string]any{"notificationId": "absent", "after": "eHg"}},
		"unknown event type":     {"notify_createSetting", base(map[string]any{"eventTypes": []string{"blocks"}})},
		"empty event type":       {"notify_createSetting", base(map[string]any{"eventTypes": []string{""}})},
		"repeated event type":    {"notify_createSetting", base(map[string]any{"eventTypes": []string{"block", "block"}})},
		"unknown event update":   {"notify_updateSetting", map[string]any{"id": id, "eventTypes": []string{"x"}}},
		"address without 0x": {"notify_createSetting", base(map[string]any{
			"filter": map[string]any{"addresses": []string{address[2:]}}})},
		"address with 0X": {"notify_createSetting", base(map[string]any{
			"filter": map[string]any{"participants": []string{"0X" + address[2:]}, "event": "E(address indexed a)"}})},
		"topic with 0X": {"notify_createSetting", base(map[string]any{
			"filter": map[string]any{"topics": []any{[]string{"0X" + strings.Repeat("a", 64)}}}})},
		"sample address without 0x": {"notify_checkExpressions", map[string]any{"log": map[string]any{"address": address[2:]}}},
		"sample from without 0x":    {"notify_checkExpressions", map[string]any{"transaction": map[string]any{"from": address[2:]}}},
		"sample to empty":           {"notify_checkExpressions", map[string]any{"transaction": map[string]any{"from": address, "to": ""}}},
		"sample hash with 0X": {"notify_checkExpressions", map[string]any{
			"block": map[string]any{"hash": "0X" + strings.Repeat("a", 64)}}},
		"sample data":            {"notify_checkExpressions", map[string]any{"log": map[string]any{"address": address, "data": "ab"}}},
		"unknown status":         {"notify_listNotifications", map[string]any{"status": []string{"done"}}},
		"unknown type filter":    {"notify_listSettings", map[string]any{"types": []string{"pager"}}},
		"unknown event filter":   {"notify_listNotifications", map[string]any{"eventTypes": []string{"x"}}},
		"log and transaction":    {"notify_checkExpressions", map[string]any{"log": map[string]any{"address": address}, "transaction": map[string]any{"from": address}}},
		"v1 sample member":       {"notify_checkExpressions", map[string]any{"log": map[string]any{"address": address, "index": 1}}},
		"decimal value":          {"notify_checkExpressions", map[string]any{"transaction": map[string]any{"from": address, "value": "1"}}},
		"sample without address": {"notify_checkExpressions", map[string]any{"log": map[string]any{}}},
	} {
		t.Run(name, func(t *testing.T) {
			c.t = t
			c.refused("alice", refusal.method, refusal.params, jsonrpc.InvalidParams)
		})
	}
	c.t = t

	// Keys and scopes, as version 1.
	for _, method := range notifyMethods {
		c.refused("", method, map[string]any{}, jsonrpc.Unauthorized)
		c.refused("reader", method, map[string]any{}, jsonrpc.Forbidden)
	}

	var done bool
	c.result("alice", "notify_deleteSetting", map[string]any{"id": id}, &done)
	assert.True(t, done)
	assert.Equal(t, "null", string(c.result("alice", "notify_getSetting", map[string]any{"id": id}, nil)))
	assert.Equal(t, "null", string(c.result("ops", "notify_getStats", map[string]any{"settingId": id}, nil)))
	for _, method := range notifyMethods {
		assert.True(t, c.answered[method], "%s: no answer that is not null was checked", method)
	}

	// A record that cannot be read is an error, never left out. Another
	// key's unreadable setting has no effect on a list of one's own.
	kv := app.storage.(notifications.KeyValueStore)
	require.NoError(t, kv.Put(ctx, notifications.NotificationSettingKey("broken"), []byte("{"+secretWebhook)))
	c.result("alice", "notify_listNotifications", map[string]any{"settingId": dead.ID}, &page)
	assert.Len(t, page.Notifications, 1)
	require.NoError(t, kv.Put(ctx, notifications.NotificationKey("n-2"), []byte("{")))
	require.NoError(t, kv.Put(ctx, notifications.NotificationHistoryKey(dead.ID, 1), []byte("{")))
	c.refused("ops", "notify_listSettings", nil, jsonrpc.InternalError)
	c.refused("alice", "notify_listNotifications", map[string]any{"settingId": dead.ID}, jsonrpc.InternalError)
	c.refused("ops", "notify_getSetting", map[string]any{"id": "broken"}, jsonrpc.InternalError)
	c.refused("ops", "notify_getNotification", map[string]any{"id": "n-2"}, jsonrpc.InternalError)
}

// TestV2NotifyUnreadableSettingIsNamed: the list of settings fails on a
// record it cannot read, and the log says which record that is.
func TestV2NotifyUnreadableSettingIsNamed(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	app, c := newNotifyApp(t, nil, zap.New(core))
	key := notifications.NotificationSettingKey("broken-setting")
	require.NoError(t, app.storage.(notifications.KeyValueStore).Put(context.Background(), key, []byte("{")))
	answer := c.refused("alice", "notify_listSettings", nil, jsonrpc.InternalError)
	assert.NotContains(t, string(answer.Error.Data), "broken-setting")
	var named []string
	for _, e := range logs.FilterMessage("failed to list settings").All() {
		assert.Equal(t, zap.ErrorLevel, e.Level)
		named = append(named, fmt.Sprint(e.ContextMap()["error"]))
	}
	require.Len(t, named, 1)
	assert.Contains(t, named[0], string(key))
}

// TestV2NotifyOptionalParamsSayNull: every optional param takes null, and the
// document says so.
func TestV2NotifyOptionalParamsSayNull(t *testing.T) {
	_, c := newNotifyApp(t, nil)
	var doc struct {
		Methods []struct {
			Name   string `json:"name"`
			Params []struct {
				Name     string         `json:"name"`
				Required bool           `json:"required"`
				Schema   map[string]any `json:"schema"`
			} `json:"params"`
		} `json:"methods"`
	}
	require.NoError(t, json.Unmarshal(c.call("", "rpc.discover", nil).Result, &doc))
	saysNull := func(schema map[string]any) bool {
		forms, _ := schema["anyOf"].([]any)
		for _, form := range forms {
			if f, ok := form.(map[string]any); ok && f["type"] == "null" {
				return true
			}
		}
		return false
	}
	var members func(path string, schema map[string]any)
	members = func(path string, schema map[string]any) {
		if forms, ok := schema["anyOf"].([]any); ok {
			for _, form := range forms {
				members(path, form.(map[string]any))
			}
		}
		properties, _ := schema["properties"].(map[string]any)
		required, _ := schema["required"].([]any)
		for name, value := range properties {
			member := value.(map[string]any)
			if !slices.Contains(required, any(name)) {
				assert.True(t, saysNull(member), "%s.%s", path, name)
			}
			members(path+"."+name, member)
		}
	}
	checked := 0
	for _, m := range doc.Methods {
		if !strings.HasPrefix(m.Name, "notify_") {
			continue
		}
		for _, p := range m.Params {
			checked++
			if !p.Required {
				assert.True(t, saysNull(p.Schema), "%s %s", m.Name, p.Name)
			}
			members(m.Name+" "+p.Name, p.Schema)
		}
	}
	assert.Greater(t, checked, 30)
}

// TestV2NotifyQuota: a key over its quota is refused with the limit code.
func TestV2NotifyQuota(t *testing.T) {
	_, c := newNotifyApp(t, func(cfg *config.Config) { cfg.Notifications.MaxSettingsPerOwner = 1 })
	create := map[string]any{"name": "s", "type": "stream", "eventTypes": []string{"block"}}
	c.result("alice", "notify_createSetting", create, nil)
	c.refused("alice", "notify_createSetting", create, jsonrpc.LimitExceeded)
}

// TestV2NotifySwitchedOff: with notifications off every method says so.
func TestV2NotifySwitchedOff(t *testing.T) {
	_, c := newNotifyApp(t, func(cfg *config.Config) { cfg.Notifications.Enabled = false })
	for _, method := range notifyMethods {
		params := map[string]any{}
		switch method {
		case "notify_listSettings", "notify_checkExpressions":
		case "notify_listNotifications", "notify_getStats":
			params["settingId"] = "x"
		case "notify_listDeliveryHistory":
			params["notificationId"] = "x"
		case "notify_createSetting":
			params = map[string]any{"name": "s", "type": "stream", "eventTypes": []string{"block"}}
		default:
			params["id"] = "x"
		}
		answer := c.refused("alice", method, params, jsonrpc.IndexIncomplete)
		assert.JSONEq(t, `{"feature":"notifications"}`, string(answer.Error.Data), method)
		assert.Equal(t, "notifications are not enabled", answer.Error.Message, method)
	}
}

// TestV2NotifyMultiChain: /chains/{id}/rpc/v2 answers from that chain's
// notification service.
func TestV2NotifyMultiChain(t *testing.T) {
	aSrv := testchain.NewServer(testchain.BuildDefault().Chain)
	bSrv := testchain.NewServer(testchain.BuildDefault().Chain)
	t.Cleanup(aSrv.Close)
	t.Cleanup(bSrv.Close)
	cfg := multiChainConfig(t, filepath.Join(t.TempDir(), "db"), chainEntry("a", aSrv.URL()), chainEntry("b", bSrv.URL()))
	cfg.API.Keys = notifyKeys
	cfg.API.RateLimit.Enabled = false
	cfg.Notifications.Enabled = true
	app, err := NewApp(cfg, zap.NewNop(), false, "")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		app.Shutdown()
	})
	chain := func(id string) *notifyClient {
		c := &notifyClient{t: t, router: app.apiServer.Router(), path: "/chains/" + id + "/rpc/v2",
			answered: map[string]bool{}}
		require.Eventually(t, func() bool {
			// Until the chain runs its routes answer an error status.
			req := httptest.NewRequest(http.MethodPost, c.path,
				strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"rpc.discover"}`))
			rec := httptest.NewRecorder()
			c.router.ServeHTTP(rec, req)
			return rec.Code == http.StatusOK
		}, time.Minute, 50*time.Millisecond, "chain %s serves its API", id)
		discovered := c.call("", "rpc.discover", nil)
		require.Nil(t, discovered.Error)
		c.document, err = schematest.Load(discovered.Result)
		require.NoError(t, err)
		return c
	}
	a, b := chain("a"), chain("b")
	var created v2Setting
	a.result("alice", "notify_createSetting",
		map[string]any{"name": "s", "type": "stream", "eventTypes": []string{"block"}}, &created)
	var page struct {
		Settings []v2Setting `json:"settings"`
	}
	b.result("alice", "notify_listSettings", nil, &page)
	assert.Empty(t, page.Settings, "chain b has its own settings")
	assert.Equal(t, "null", string(b.result("alice", "notify_getSetting", map[string]any{"id": created.ID}, nil)))
	a.result("alice", "notify_listSettings", nil, &page)
	require.Len(t, page.Settings, 1)
	assert.Equal(t, created.ID, page.Settings[0].ID)
}
