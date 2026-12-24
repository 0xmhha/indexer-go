package jsonrpc

import (
	"context"
	"encoding/json"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
)

// SetNotificationService sets the notification service of this handler
// (each chain's handler has its own in multichain mode).
func (h *Handler) SetNotificationService(service notifications.Service) {
	h.notifications = service
}

// Notification methods

const (
	// notificationPrefix starts the names that need notify_write.
	notificationPrefix = "notification_"
	// notificationSubject is what their scope errors call them.
	notificationSubject = "notification methods"
)

// getNotificationSettings returns notification settings
func (h *Handler) getNotificationSettings(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		Types   []string `json:"types,omitempty"`
		Enabled *bool    `json:"enabled,omitempty"`
		Limit   int      `json:"limit,omitempty"`
		Offset  int      `json:"offset,omitempty"`
	}

	if len(params) > 0 {
		if err := json.Unmarshal(params, &input); err != nil {
			return nil, NewError(InvalidParams, "invalid params", err.Error())
		}
	}

	filter := &notifications.SettingsFilter{
		Limit:   input.Limit,
		Offset:  input.Offset,
		Enabled: input.Enabled,
	}

	if filter.Limit <= 0 {
		filter.Limit = 100
	}

	for _, t := range input.Types {
		filter.Types = append(filter.Types, notifications.NotificationType(t))
	}

	settings, err := h.notificationsFor(ctx).ListSettings(ctx, filter)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to list settings", err)
	}

	return settings, nil
}

// getNotificationSetting returns a single notification setting
func (h *Handler) getNotificationSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.ID == "" {
		return nil, NewError(InvalidParams, "id is required", nil)
	}

	setting, err := h.notificationsFor(ctx).GetSetting(ctx, input.ID)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to get setting", err)
	}

	return setting, nil
}

// createNotificationSetting creates a new notification setting
func (h *Handler) createNotificationSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		Name        string                   `json:"name"`
		Type        string                   `json:"type"`
		Enabled     *bool                    `json:"enabled,omitempty"`
		Delivery    string                   `json:"delivery,omitempty"`
		PayloadForm string                   `json:"payloadVersion,omitempty"`
		Condition   string                   `json:"condition,omitempty"`
		Payload     string                   `json:"payload,omitempty"`
		Channels    []string                 `json:"channels,omitempty"`
		EventTypes  []string                 `json:"eventTypes"`
		Filter      *notificationFilterInput `json:"filter,omitempty"`
		Destination notificationDestInput    `json:"destination"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.Name == "" {
		return nil, NewError(InvalidParams, "name is required", nil)
	}

	if input.Type == "" {
		return nil, NewError(InvalidParams, "type is required", nil)
	}

	if len(input.EventTypes) == 0 {
		return nil, NewError(InvalidParams, "eventTypes is required", nil)
	}

	setting := &notifications.NotificationSetting{
		Name:    input.Name,
		Type:    notifications.NotificationType(input.Type),
		Enabled: true,
	}

	if input.Enabled != nil {
		setting.Enabled = *input.Enabled
	}
	setting.Delivery = notifications.Delivery(input.Delivery)
	setting.PayloadVersion = notifications.PayloadVersion(input.PayloadForm)
	setting.Condition, setting.Payload = input.Condition, input.Payload
	for _, c := range input.Channels {
		setting.Channels = append(setting.Channels, notifications.NotificationType(c))
	}

	for _, et := range input.EventTypes {
		setting.EventTypes = append(setting.EventTypes, notifications.EventType(et))
	}

	if input.Filter != nil {
		filter, err := parseJSONRPCNotifyFilter(input.Filter)
		if err != nil {
			return nil, NewError(InvalidParams, err.Error(), nil)
		}
		setting.Filter = filter
	}

	setting.Destination = parseJSONRPCDestination(input.Destination)

	created, err := h.notificationsFor(ctx).CreateSetting(ctx, setting)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to create setting", err)
	}

	return created, nil
}

// updateNotificationSetting updates a notification setting
func (h *Handler) updateNotificationSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		ID          string                   `json:"id"`
		Name        *string                  `json:"name,omitempty"`
		Enabled     *bool                    `json:"enabled,omitempty"`
		Delivery    *string                  `json:"delivery,omitempty"`
		PayloadForm *string                  `json:"payloadVersion,omitempty"`
		Condition   *string                  `json:"condition,omitempty"`
		Payload     *string                  `json:"payload,omitempty"`
		Channels    *[]string                `json:"channels,omitempty"`
		EventTypes  []string                 `json:"eventTypes,omitempty"`
		Filter      *notificationFilterInput `json:"filter,omitempty"`
		Destination *notificationDestInput   `json:"destination,omitempty"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.ID == "" {
		return nil, NewError(InvalidParams, "id is required", nil)
	}

	existing, err := h.notificationsFor(ctx).GetSetting(ctx, input.ID)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to get setting", err)
	}
	if existing == nil {
		return nil, NewError(InvalidParams, "setting not found", nil)
	}

	if input.Name != nil {
		existing.Name = *input.Name
	}

	if input.Enabled != nil {
		existing.Enabled = *input.Enabled
	}
	if input.Delivery != nil {
		existing.Delivery = notifications.Delivery(*input.Delivery)
	}
	if input.PayloadForm != nil {
		existing.PayloadVersion = notifications.PayloadVersion(*input.PayloadForm)
	}
	if input.Condition != nil {
		existing.Condition = *input.Condition
	}
	if input.Payload != nil {
		existing.Payload = *input.Payload
	}
	if input.Channels != nil {
		existing.Channels = nil
		for _, c := range *input.Channels {
			existing.Channels = append(existing.Channels, notifications.NotificationType(c))
		}
	}

	if len(input.EventTypes) > 0 {
		existing.EventTypes = nil
		for _, et := range input.EventTypes {
			existing.EventTypes = append(existing.EventTypes, notifications.EventType(et))
		}
	}

	if input.Filter != nil {
		filter, err := parseJSONRPCNotifyFilter(input.Filter)
		if err != nil {
			return nil, NewError(InvalidParams, err.Error(), nil)
		}
		existing.Filter = filter
	}

	if input.Destination != nil {
		existing.Destination = parseJSONRPCDestination(*input.Destination)
	}

	updated, err := h.notificationsFor(ctx).UpdateSetting(ctx, existing)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to update setting", err)
	}

	return updated, nil
}

// deleteNotificationSetting deletes a notification setting
func (h *Handler) deleteNotificationSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.ID == "" {
		return nil, NewError(InvalidParams, "id is required", nil)
	}

	if err := h.notificationsFor(ctx).DeleteSetting(ctx, input.ID); err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to delete setting", err)
	}

	return map[string]bool{"success": true}, nil
}

// getNotifications returns notifications
func (h *Handler) getNotifications(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		SettingID  string   `json:"settingId,omitempty"`
		Status     []string `json:"status,omitempty"`
		EventTypes []string `json:"eventTypes,omitempty"`
		Limit      int      `json:"limit,omitempty"`
		Offset     int      `json:"offset,omitempty"`
	}

	if len(params) > 0 {
		if err := json.Unmarshal(params, &input); err != nil {
			return nil, NewError(InvalidParams, "invalid params", err.Error())
		}
	}

	filter := &notifications.NotificationsFilter{
		SettingID: input.SettingID,
		Limit:     input.Limit,
		Offset:    input.Offset,
	}

	if filter.Limit <= 0 {
		filter.Limit = 100
	}

	for _, s := range input.Status {
		filter.Status = append(filter.Status, notifications.DeliveryStatus(s))
	}

	for _, et := range input.EventTypes {
		filter.EventTypes = append(filter.EventTypes, notifications.EventType(et))
	}

	notifs, err := h.notificationsFor(ctx).ListNotifications(ctx, filter)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to list notifications", err)
	}

	return notifs, nil
}

// getNotification returns a single notification
func (h *Handler) getNotification(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.ID == "" {
		return nil, NewError(InvalidParams, "id is required", nil)
	}

	notif, err := h.notificationsFor(ctx).GetNotification(ctx, input.ID)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to get notification", err)
	}

	return notif, nil
}

// getNotificationStats returns notification statistics
func (h *Handler) getNotificationStats(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		SettingID string `json:"settingId"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.SettingID == "" {
		return nil, NewError(InvalidParams, "settingId is required", nil)
	}

	stats, err := h.notificationsFor(ctx).GetStats(ctx, input.SettingID)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to get stats", err)
	}

	return stats, nil
}

// getDeliveryHistory returns delivery history for a notification
func (h *Handler) getDeliveryHistory(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		NotificationID string `json:"notificationId"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.NotificationID == "" {
		return nil, NewError(InvalidParams, "notificationId is required", nil)
	}

	history, err := h.notificationsFor(ctx).GetDeliveryHistory(ctx, input.NotificationID)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to get delivery history", err)
	}

	return history, nil
}

// testNotificationSetting tests a notification setting
func (h *Handler) testNotificationSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.ID == "" {
		return nil, NewError(InvalidParams, "id is required", nil)
	}

	result, err := h.notificationsFor(ctx).TestSetting(ctx, input.ID)
	if err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to test setting", err)
	}

	return result, nil
}

// retryNotification retries a failed notification
func (h *Handler) retryNotification(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.ID == "" {
		return nil, NewError(InvalidParams, "id is required", nil)
	}

	if err := h.notificationsFor(ctx).RetryNotification(ctx, input.ID); err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to retry notification", err)
	}

	return map[string]bool{"success": true}, nil
}

// cancelNotification cancels a pending notification
func (h *Handler) cancelNotification(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	if h.notifications == nil {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}

	var input struct {
		ID string `json:"id"`
	}

	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}

	if input.ID == "" {
		return nil, NewError(InvalidParams, "id is required", nil)
	}

	if err := h.notificationsFor(ctx).CancelNotification(ctx, input.ID); err != nil {
		return nil, notificationFailure(ctx, h.logger, "failed to cancel notification", err)
	}

	return map[string]bool{"success": true}, nil
}

// Helper types and functions

// notificationFilterInput is a filter as a request gives it.
type notificationFilterInput = notifications.FilterInput

type notificationDestInput struct {
	WebhookURL      string   `json:"webhookURL,omitempty"`
	WebhookSecret   string   `json:"webhookSecret,omitempty"`
	EmailTo         []string `json:"emailTo,omitempty"`
	EmailSubject    string   `json:"emailSubject,omitempty"`
	SlackWebhookURL string   `json:"slackWebhookURL,omitempty"`
	SlackChannel    string   `json:"slackChannel,omitempty"`
	SlackUsername   string   `json:"slackUsername,omitempty"`
}

func parseJSONRPCNotifyFilter(input *notificationFilterInput) (*notifications.NotifyFilter, error) {
	if input == nil {
		return nil, nil
	}
	return input.Parse()
}

func parseJSONRPCDestination(input notificationDestInput) notifications.Destination {
	return notifications.Destination{
		WebhookURL:      input.WebhookURL,
		WebhookSecret:   input.WebhookSecret,
		EmailTo:         input.EmailTo,
		EmailSubject:    input.EmailSubject,
		SlackWebhookURL: input.SlackWebhookURL,
		SlackChannel:    input.SlackChannel,
		SlackUsername:   input.SlackUsername,
	}
}

// GetNotificationMethods returns the names of the notification methods.
func GetNotificationMethods() []string {
	specs := notificationSpecs()
	names := make([]string, len(specs))
	for i := range specs {
		names[i] = specs[i].Name
	}
	return names
}

// checkNotificationExpressions is a dry run of a setting's condition and
// payload over an optional sample log or transaction
// (notifications.ExpressionCheck); nothing is stored or sent.
func (h *Handler) checkNotificationExpressions(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	checker, ok := h.notifications.(interface {
		CheckExpressions(notifications.ExpressionCheck) (*notifications.ExpressionCheckResult, error)
	})
	if !ok {
		return nil, NewError(InternalError, "notification service not enabled", nil)
	}
	var input notifications.ExpressionCheck
	if err := json.Unmarshal(params, &input); err != nil {
		return nil, NewError(InvalidParams, "invalid params", err.Error())
	}
	out, err := checker.CheckExpressions(input)
	if err != nil {
		if notifications.IsSampleError(err) {
			return nil, NewError(InvalidParams, err.Error(), nil)
		}
		return nil, notificationFailure(ctx, h.logger, "failed to check expressions", err)
	}
	return out, nil
}

// notificationsFor is the notification service as the request's API key
// sees it: its own settings only, everything for an operator key.
func (h *Handler) notificationsFor(ctx context.Context) notifications.Service {
	label, _ := middleware.APIKeyFromContext(ctx)
	return notifications.ForCaller(h.notifications, label)
}

// notificationSpecs describes the methods of this file. Settings hold webhook
// destinations and secrets, and creating one makes the server send requests,
// so every method needs notify_write. None reads the indexed data, so none
// takes the query snapshot.
func notificationSpecs() []Spec {
	id := required("id", ParamString)
	// settingFields are the members a setting is created or updated with;
	// name, type and eventTypes differ between the two.
	strs := func(p ParamDescriptor) ParamDescriptor { return each(p, optional("", ParamString)) }
	addresses := func(p ParamDescriptor) ParamDescriptor {
		return each(p, patterned(optional("", ParamString), patternAddressNoX))
	}
	// atLeastOne is for the list a setting cannot be created without.
	atLeastOne := func(p ParamDescriptor) ParamDescriptor {
		p.MinItems = 1
		return p
	}
	topic := patterned(optional("", ParamString), patternWordAnyX)
	topics := each(optional("topics", ParamArray),
		ParamDescriptor{Type: ParamArray, Nullable: true, Items: &topic})
	settingFields := []ParamDescriptor{
		optional("enabled", ParamBoolean),
		optional("delivery", ParamString),
		optional("payloadVersion", ParamString),
		optional("condition", ParamString),
		optional("payload", ParamString),
		strs(optional("channels", ParamArray)),
		{Name: "filter", Type: ParamObject, Fields: []ParamDescriptor{
			addresses(optional("addresses", ParamArray)),
			topics,
			optional("minValue", ParamString),
			optional("event", ParamString),
			addresses(optional("participants", ParamArray)),
		}},
		{Name: "destination", Type: ParamObject, Description: "what type and channels need: webhookURL for webhook, " +
			"emailTo for email, slackWebhookURL for slack; nothing for stream", Fields: []ParamDescriptor{
			optional("webhookURL", ParamString),
			optional("webhookSecret", ParamString),
			strs(optional("emailTo", ParamArray)),
			optional("emailSubject", ParamString),
			optional("slackWebhookURL", ParamString),
			optional("slackChannel", ParamString),
			optional("slackUsername", ParamString),
		}},
	}
	spec := func(name, summary string, access AccessMode, builtin func(*Handler, context.Context, json.RawMessage) (interface{}, *Error), params ...ParamDescriptor) Spec {
		return Spec{Name: name, Summary: summary, Params: params, ParamStructure: ParamsByName, Access: access,
			Scope: middleware.ScopeNotifyWrite, ScopeSubject: notificationSubject, NoSnapshot: true, builtin: builtin}
	}
	return []Spec{
		spec("notification_getSettings", "Returns the notification settings.", AccessRead,
			(*Handler).getNotificationSettings,
			strs(optional("types", ParamArray)), optional("enabled", ParamBoolean),
			optional("limit", ParamInteger), optional("offset", ParamInteger)),
		spec("notification_getSetting", "Returns a notification setting.", AccessRead,
			(*Handler).getNotificationSetting, id),
		spec("notification_createSetting", "Creates a notification setting.", AccessMutate,
			(*Handler).createNotificationSetting,
			append([]ParamDescriptor{required("name", ParamString), required("type", ParamString), atLeastOne(strs(required("eventTypes", ParamArray)))},
				settingFields...)...),
		spec("notification_updateSetting", "Changes a notification setting.", AccessMutate,
			(*Handler).updateNotificationSetting,
			append([]ParamDescriptor{id, optional("name", ParamString), strs(optional("eventTypes", ParamArray))},
				settingFields...)...),
		spec("notification_deleteSetting", "Deletes a notification setting.", AccessMutate,
			(*Handler).deleteNotificationSetting, id),
		spec("notification_list", "Returns notifications.", AccessRead,
			(*Handler).getNotifications,
			optional("settingId", ParamString), strs(optional("status", ParamArray)), strs(optional("eventTypes", ParamArray)),
			optional("limit", ParamInteger), optional("offset", ParamInteger)),
		spec("notification_get", "Returns a notification.", AccessRead,
			(*Handler).getNotification, id),
		spec("notification_getStats", "Returns the delivery statistics of a setting.", AccessRead,
			(*Handler).getNotificationStats, required("settingId", ParamString)),
		spec("notification_getHistory", "Returns the delivery attempts of a notification.", AccessRead,
			(*Handler).getDeliveryHistory, required("notificationId", ParamString)),
		spec("notification_test", "Sends a test notification of a setting.", AccessMutate,
			(*Handler).testNotificationSetting, id),
		spec("notification_retry", "Retries a failed notification.", AccessMutate,
			(*Handler).retryNotification, id),
		spec("notification_cancel", "Cancels a pending notification.", AccessMutate,
			(*Handler).cancelNotification, id),
		spec("notification_checkExpressions", "Tries a condition and a payload on a sample event.", AccessRead,
			(*Handler).checkNotificationExpressions,
			optional("event", ParamString), optional("condition", ParamString), optional("payload", ParamString),
			optional("log", ParamObject), optional("transaction", ParamObject), optional("block", ParamObject)),
	}
}
