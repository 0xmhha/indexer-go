package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/api/jsonrpc"
)

// TestV2NotifyWholeAnswers compares whole answers over stored records whose
// members all differ, and the filters and cursors of the lists.
func TestV2NotifyWholeAnswers(t *testing.T) {
	app, c := newNotifyApp(t, nil)
	store := notifyStore(t, app)
	ctx := context.Background()

	at := func(second int) time.Time { return time.Date(2026, 1, 2, 3, 4, second, 0, time.UTC) }
	text := func(second int) string { return at(second).Format(time.RFC3339) }
	addressA, addressB := "0x"+strings.Repeat("a1", 20), "0x"+strings.Repeat("b2", 20)
	topic := "0x" + strings.Repeat("c3", 32)
	minValue := "255"
	const event = "Transfer(address indexed from,address indexed to,uint256 value)"

	full := &notifications.NotificationSetting{
		ID: "s-full", Name: "full", Type: notifications.NotificationTypeWebhook,
		Channels: []notifications.NotificationType{notifications.NotificationTypeSlack},
		Enabled:  false, CreatedAt: at(1), UpdatedAt: at(2),
		EventTypes: []notifications.EventType{notifications.EventTypeLog, notifications.EventTypeReorg},
		Filter: &notifications.NotifyFilter{
			Addresses: []common.Address{common.HexToAddress(addressA)},
			Topics:    [][]common.Hash{{common.HexToHash(topic)}}, MinValue: &minValue, Event: event,
			Participants: []common.Address{common.HexToAddress(addressB)},
		},
		Destination: notifications.Destination{
			WebhookURL: "https://hook.example:8443/" + secretPath, WebhookSecret: secretWebhook,
			WebhookHeaders: map[string]string{"X-B": "2", "Authorization": secretHeader},
			EmailTo:        []string{"to@example.com"}, EmailCC: []string{"cc@example.com"}, EmailSubject: "subject",
			SlackWebhookURL: "https://slack.example/services/" + secretSlack,
			SlackChannel:    "#channel", SlackUsername: "bot",
		},
		Owner: "alice", Delivery: notifications.DeliveryFast, PayloadVersion: notifications.PayloadV2,
		Condition: "true", Payload: "log.address",
	}
	require.NoError(t, store.SaveSetting(ctx, full))
	require.NoError(t, store.SaveSetting(ctx, &notifications.NotificationSetting{
		ID: "s-plain", Name: "plain", Type: notifications.NotificationTypeStream, Enabled: true, Owner: "alice",
		EventTypes: []notifications.EventType{notifications.EventTypeBlock}}))

	sentAt, next := at(5), at(6)
	sent := &notifications.Notification{
		ID: "n-sent", SettingID: full.ID, Type: notifications.NotificationTypeSlack,
		EventType: notifications.EventTypeLog, Status: notifications.DeliveryStatusSent, RetryCount: 2,
		CreatedAt: at(4), SentAt: &sentAt, NextRetry: &next, Error: "slow destination",
		Payload: &notifications.EventPayload{PayloadVersion: notifications.PayloadV2, ChainID: 8, BlockNumber: 255,
			BlockHash: common.HexToHash(topic), Timestamp: at(3), EventType: notifications.EventTypeLog,
			Data: json.RawMessage(`{"n":1}`), Decoded: map[string]string{"a": "1"}, Result: json.RawMessage(`"r"`)},
	}
	require.NoError(t, store.SaveNotification(ctx, sent))
	require.NoError(t, store.SaveNotification(ctx, &notifications.Notification{
		ID: "n-retrying", SettingID: full.ID, Type: notifications.NotificationTypeWebhook,
		EventType: notifications.EventTypeReorg, Status: notifications.DeliveryStatusRetrying,
		CreatedAt: at(7), NextRetry: &next}))

	for attempt, r := range []notifications.DeliveryResult{
		{Success: false, StatusCode: 503, Error: "unavailable", DeliveredAt: at(9), Duration: 11},
		{Success: true, StatusCode: 201, DeliveredAt: at(11), Duration: 42},
	} {
		require.NoError(t, store.SaveDeliveryHistory(ctx, &notifications.DeliveryHistory{
			NotificationID: sent.ID, SettingID: full.ID, Attempt: attempt + 1,
			Timestamp: at(8 + 2*attempt), Result: &r}))
	}
	lastSent, lastFailed := at(12), at(13)
	stats, err := json.Marshal(notifications.NotificationStats{SettingID: full.ID, TotalSent: 3, TotalFailed: 1,
		LastSentAt: &lastSent, LastFailedAt: &lastFailed, AvgDeliveryMs: 7, SuccessRate: 75})
	require.NoError(t, err)
	require.NoError(t, app.storage.(notifications.KeyValueStore).Put(ctx,
		notifications.NotificationStatsKey(full.ID), stats))

	whole := func(method string, params map[string]any, want map[string]any) {
		t.Helper()
		got := c.result("alice", method, params, nil)
		expected, err := json.Marshal(want)
		require.NoError(t, err)
		assert.JSONEq(t, string(expected), string(got), method)
	}
	whole("notify_getSetting", map[string]any{"id": full.ID}, map[string]any{
		"id": full.ID, "name": "full", "type": "webhook", "channels": []string{"slack"}, "enabled": false,
		"createdAt": text(1), "updatedAt": text(2), "eventTypes": []string{"log", "reorg"},
		"filter": map[string]any{"addresses": []string{addressA}, "topics": [][]string{{topic}},
			"minValue": "0xff", "event": event, "participants": []string{addressB}},
		"destination": map[string]any{
			"hasWebhookURL": true, "webhookOrigin": "https://hook.example:8443", "hasWebhookSecret": true,
			"webhookHeaderNames": []string{"Authorization", "X-B"}, "emailTo": []string{"to@example.com"},
			"emailCC": []string{"cc@example.com"}, "emailSubject": "subject", "hasSlackWebhookURL": true,
			"slackWebhookOrigin": "https://slack.example", "slackChannel": "#channel", "slackUsername": "bot",
		},
		"owner": "alice", "delivery": "fast", "payloadVersion": "v2", "condition": "true", "payload": "log.address",
	})
	whole("notify_getNotification", map[string]any{"id": sent.ID}, map[string]any{
		"id": sent.ID, "settingId": full.ID, "type": "slack", "eventType": "log", "status": "sent",
		"failedAttempts": 2, "nextRetryAt": nil, "createdAt": text(4), "sentAt": text(5),
		"error": "slow destination",
		"payload": map[string]any{"payloadVersion": "v2", "chainId": "0x8", "blockNumber": "0xff",
			"blockHash": topic, "timestamp": text(3), "eventType": "log", "data": map[string]any{"n": 1},
			"decoded": map[string]any{"a": "1"}, "result": "r"},
	})
	whole("notify_getNotification", map[string]any{"id": "n-retrying"}, map[string]any{
		"id": "n-retrying", "settingId": full.ID, "type": "webhook", "eventType": "reorg", "status": "retrying",
		"failedAttempts": 0, "nextRetryAt": text(6), "createdAt": text(7), "sentAt": nil, "error": nil,
		"payload": nil,
	})
	whole("notify_listDeliveryHistory", map[string]any{"notificationId": sent.ID}, map[string]any{
		"nextCursor": nil,
		"attempts": []any{
			map[string]any{"attempt": 1, "recordedAt": text(8), "success": false, "statusCode": 503,
				"error": "unavailable", "deliveredAt": text(9), "durationMs": 11},
			map[string]any{"attempt": 2, "recordedAt": text(10), "success": true, "statusCode": 201,
				"error": nil, "deliveredAt": text(11), "durationMs": 42},
		},
	})
	whole("notify_getStats", map[string]any{"settingId": full.ID}, map[string]any{
		"settingId": full.ID, "totalSent": 3, "totalFailed": 1, "lastSentAt": text(12),
		"lastFailedAt": text(13), "successRatePercent": 75,
	})

	// The list filters.
	ids := func(method, member string, params map[string]any) []string {
		t.Helper()
		var page map[string]json.RawMessage
		c.result("alice", method, params, &page)
		var items []struct {
			ID string `json:"id"`
		}
		require.NoError(t, json.Unmarshal(page[member], &items))
		out := []string{}
		for _, item := range items {
			out = append(out, item.ID)
		}
		return out
	}
	for _, f := range []struct {
		params map[string]any
		want   []string
	}{
		{map[string]any{}, []string{"s-full", "s-plain"}},
		{map[string]any{"enabled": true}, []string{"s-plain"}},
		{map[string]any{"enabled": false}, []string{"s-full"}},
		{map[string]any{"types": []string{"slack"}}, []string{"s-full"}},
	} {
		assert.Equal(t, f.want, ids("notify_listSettings", "settings", f.params), "%v", f.params)
	}
	for _, f := range []struct {
		params map[string]any
		want   []string
	}{
		{map[string]any{}, []string{"n-retrying", "n-sent"}},
		{map[string]any{"eventTypes": []string{"log"}}, []string{"n-sent"}},
		{map[string]any{"eventTypes": []string{"reorg"}}, []string{"n-retrying"}},
		{map[string]any{"status": []string{"sent"}}, []string{"n-sent"}},
	} {
		f.params["settingId"] = full.ID
		assert.Equal(t, f.want, ids("notify_listNotifications", "notifications", f.params), "%v", f.params)
	}

	// A cursor continues the list it was made for and no other.
	cursor := func(method string, params map[string]any) string {
		t.Helper()
		params["limit"] = 1
		var page struct {
			NextCursor string `json:"nextCursor"`
		}
		c.result("alice", method, params, &page)
		require.NotEmpty(t, page.NextCursor, method)
		return page.NextCursor
	}
	settings := cursor("notify_listSettings", map[string]any{})
	list := cursor("notify_listNotifications", map[string]any{"settingId": full.ID})
	history := cursor("notify_listDeliveryHistory", map[string]any{"notificationId": sent.ID})
	assert.Equal(t, []string{"s-plain"}, ids("notify_listSettings", "settings", map[string]any{"after": settings}))
	for name, refusal := range map[string]struct {
		method string
		params map[string]any
	}{
		"history for settings":       {"notify_listSettings", map[string]any{"after": history}},
		"notifications for settings": {"notify_listSettings", map[string]any{"after": list}},
		"other settings filter":      {"notify_listSettings", map[string]any{"after": settings, "enabled": true}},
		"settings for notifications": {"notify_listNotifications", map[string]any{"settingId": full.ID, "after": settings}},
		"other setting":              {"notify_listNotifications", map[string]any{"settingId": "s-plain", "after": list}},
		"other status filter": {"notify_listNotifications", map[string]any{"settingId": full.ID, "after": list,
			"status": []string{"sent"}}},
		"settings for history": {"notify_listDeliveryHistory", map[string]any{"notificationId": sent.ID, "after": settings}},
		"other notification":   {"notify_listDeliveryHistory", map[string]any{"notificationId": "n-retrying", "after": history}},
	} {
		answer := c.call("alice", refusal.method, refusal.params)
		if assert.NotNil(t, answer.Error, "%s: answered %s", name, answer.Result) {
			assert.Equal(t, jsonrpc.InvalidParams, answer.Error.Code, name)
		}
	}
}
