package jsonrpc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/pkg/storage"
)

var errGone = errors.New("removed by another request")

// goneNotifications finds a setting or notification once: it is removed
// between the ownership check of a method and the call that follows.
type goneNotifications struct {
	emptyNotifications
	settingReads, notificationReads *int
}

func (g goneNotifications) GetSetting(context.Context, string) (*notifications.NotificationSetting, error) {
	*g.settingReads++
	if *g.settingReads > 1 {
		return nil, nil
	}
	return &notifications.NotificationSetting{}, nil
}

func (g goneNotifications) GetNotification(ctx context.Context, id string) (*notifications.Notification, error) {
	*g.notificationReads++
	if *g.notificationReads > 1 {
		return nil, nil
	}
	return g.emptyNotifications.GetNotification(ctx, id)
}

func (goneNotifications) UpdateSetting(context.Context, *notifications.NotificationSetting) (*notifications.NotificationSetting, error) {
	return nil, errGone
}
func (goneNotifications) DeleteSetting(context.Context, string) error { return errGone }
func (goneNotifications) GetStats(context.Context, string) (*notifications.NotificationStats, error) {
	return nil, errGone
}
func (goneNotifications) TestSetting(context.Context, string) (*notifications.DeliveryResult, error) {
	return nil, errGone
}
func (goneNotifications) RetryNotification(context.Context, string) error  { return errGone }
func (goneNotifications) CancelNotification(context.Context, string) error { return errGone }

// failedDelivery reports a delivery as done and as an error at once.
type failedDelivery struct{ emptyNotifications }

func (failedDelivery) TestSetting(context.Context, string) (*notifications.DeliveryResult, error) {
	return &notifications.DeliveryResult{Success: true}, errors.New("the connection broke")
}

func callNotify(t *testing.T, svc notifications.Service, method, params string) (any, *Error) {
	t.Helper()
	store, err := storage.NewPebbleStorage(storage.DefaultConfig(t.TempDir()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	h := NewHandler(store, zap.NewNop())
	t.Cleanup(h.Close)
	h.SetNotificationService(svc)
	ctx := keyContext("op", middleware.ScopeNotifyWrite)
	return h.dispatch(ctx, ProtocolV2, method, json.RawMessage(params))
}

func TestV2NotifyRemovedAfterTheCheck(t *testing.T) {
	const id = `{"id":"1"}`
	for method, c := range map[string]struct{ params, refusal string }{
		methodNotifyDeleteSetting: {id, settingNotFound},
		methodNotifyUpdateSetting: {id, settingNotFound},
		methodNotifyTestSetting:   {id, settingNotFound},
		methodNotifyRetry:         {id, notificationNotFound},
		methodNotifyCancel:        {`{"id":"` + pendingNotification + `"}`, notificationNotFound},
		// getStats answers null for a setting the key does not have.
		methodNotifyGetStats: {`{"settingId":"1"}`, ""},
	} {
		t.Run(method, func(t *testing.T) {
			svc := goneNotifications{settingReads: new(int), notificationReads: new(int)}
			result, rpcErr := callNotify(t, svc, method, c.params)
			if c.refusal == "" {
				require.Nil(t, rpcErr)
				assert.Equal(t, nullResult(), result)
				return
			}
			require.NotNil(t, rpcErr)
			assert.Equal(t, InvalidParams, rpcErr.Code, rpcErr.Message)
			assert.Equal(t, c.refusal, rpcErr.Data)
		})
	}
}

func TestV2NotifyTestSettingWithAnError(t *testing.T) {
	result, rpcErr := callNotify(t, failedDelivery{}, methodNotifyTestSetting, `{"id":"1"}`)
	require.Nil(t, rpcErr)
	out, ok := result.(notifyTestResult)
	require.True(t, ok)
	assert.False(t, out.Success)
}
