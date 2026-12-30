package jsonrpc

// The notify_* methods of version 2: the notification_* methods of version 1
// with by-name params, described results and paged lists. Keys, scopes and
// ownership are those of version 1.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/ethereum/go-ethereum/common/hexutil"

	"github.com/0xmhha/indexer-go/internal/api/middleware"
	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/publicerror"
)

// The names of the version 2 notification methods.
const (
	methodNotifyListSettings        = "notify_listSettings"
	methodNotifyGetSetting          = "notify_getSetting"
	methodNotifyCreateSetting       = "notify_createSetting"
	methodNotifyUpdateSetting       = "notify_updateSetting"
	methodNotifyDeleteSetting       = "notify_deleteSetting"
	methodNotifyListNotifications   = "notify_listNotifications"
	methodNotifyGetNotification     = "notify_getNotification"
	methodNotifyGetStats            = "notify_getStats"
	methodNotifyListDeliveryHistory = "notify_listDeliveryHistory"
	methodNotifyTestSetting         = "notify_testSetting"
	methodNotifyRetry               = "notify_retryNotification"
	methodNotifyCancel              = "notify_cancelNotification"
	methodNotifyCheckExpressions    = "notify_checkExpressions"
)

// notificationsFeature is what a switched off notification service is called
// in the answer.
const notificationsFeature = "notifications"

// notificationsOffMessage is the message of IndexIncomplete when the
// notification service is switched off.
const notificationsOffMessage = "notifications are not enabled"

// notificationsOff answers a call while notifications are switched off.
func notificationsOff() *Error {
	const message = notificationsOffMessage
	refusal := incompleteIndex{feature: notificationsFeature}
	return NewError(IndexIncomplete, message, refusal.Extensions())
}

// The forms of the hex params, as their patterns in the document.
var (
	notifyAddressForm = regexp.MustCompile(patternAddress)
	notifyHashForm    = regexp.MustCompile(patternHash32)
	notifyDataForm    = regexp.MustCompile(patternNotifyData)
)

// patternNotifyData is the data of a sample log: whole bytes in hex.
const patternNotifyData = `^0x([0-9a-fA-F]{2})*$`

// quotaExceededMessage answers a key that holds its most settings.
const quotaExceededMessage = "notification settings quota exceeded"

// The answers about what is not there, or is another key's.
const (
	settingNotFound      = "setting not found"
	notificationNotFound = "notification not found"
)

// The values eventTypes and the list filters take.
var (
	notifyChannelTypes = []notifications.NotificationType{notifications.NotificationTypeWebhook,
		notifications.NotificationTypeEmail, notifications.NotificationTypeSlack, notifications.NotificationTypeStream}
	notifyEventTypes = []notifications.EventType{notifications.EventTypeBlock, notifications.EventTypeTransaction,
		notifications.EventTypeLog, notifications.EventTypeContractCreation, notifications.EventTypeTokenTransfer,
		notifications.EventTypeReorg}
	notifyStatuses = []notifications.DeliveryStatus{notifications.DeliveryStatusPending,
		notifications.DeliveryStatusSent, notifications.DeliveryStatusFailed,
		notifications.DeliveryStatusRetrying, notifications.DeliveryStatusCancelled}
)

// notifySettingReq is the params of createSetting and updateSetting.
type notifySettingReq struct {
	ID             json.RawMessage `json:"id"`
	Name           json.RawMessage `json:"name"`
	Type           json.RawMessage `json:"type"`
	Enabled        json.RawMessage `json:"enabled"`
	Delivery       json.RawMessage `json:"delivery"`
	PayloadVersion json.RawMessage `json:"payloadVersion"`
	Condition      json.RawMessage `json:"condition"`
	Payload        json.RawMessage `json:"payload"`
	Channels       json.RawMessage `json:"channels"`
	EventTypes     json.RawMessage `json:"eventTypes"`
	Filter         json.RawMessage `json:"filter"`
	Destination    json.RawMessage `json:"destination"`
}

type notifyFilterReq struct {
	Addresses    []string        `json:"addresses"`
	Topics       [][]string      `json:"topics"`
	MinValue     json.RawMessage `json:"minValue"`
	Event        string          `json:"event"`
	Participants []string        `json:"participants"`
}

// notifyDestinationReq is the destination of a setting to create or update.
type notifyDestinationReq struct {
	WebhookURL      json.RawMessage `json:"webhookURL"`
	WebhookSecret   json.RawMessage `json:"webhookSecret"`
	EmailTo         json.RawMessage `json:"emailTo"`
	EmailSubject    json.RawMessage `json:"emailSubject"`
	SlackWebhookURL json.RawMessage `json:"slackWebhookURL"`
	SlackChannel    json.RawMessage `json:"slackChannel"`
	SlackUsername   json.RawMessage `json:"slackUsername"`
}

// notifySettingParams returns the params createSetting and updateSetting
// share.
func notifySettingParams() []ParamDescriptor {
	str := func(name, text string) ParamDescriptor { return described(optional(name, ParamString), text) }
	list := func(name, text string, item ParamDescriptor) ParamDescriptor {
		return each(described(optional(name, ParamArray), text), item)
	}
	object := func(name, about string, fields ...ParamDescriptor) ParamDescriptor {
		p := described(optional(name, ParamObject), about)
		p.Fields = fields
		return p
	}
	text := ParamDescriptor{Type: ParamString}
	address := ParamDescriptor{Type: ParamAddress, Pattern: patternAddress}
	hash := ParamDescriptor{Type: ParamHash, Pattern: patternHash32}
	return []ParamDescriptor{
		described(optional("enabled", ParamBoolean), "true when a new setting leaves it out"),
		str("delivery", `durable or fast; "" is durable`),
		str("payloadVersion", `v1 or v2; "" is v2, which a new setting without it gets`),
		str("condition", `a CEL expression; "" removes it`),
		str("payload", `a CEL expression; "" removes it`),
		list("channels", "further channels besides type; [] removes them", text),
		object("filter", "replaces the whole filter; {} is no filter",
			list("addresses", "", address),
			list("topics", "the options of each topic position", ParamDescriptor{Type: ParamArray, Nullable: true, Items: &hash}),
			described(patterned(optional("minValue", ParamString), patternQuantity), "a hex quantity"),
			str("event", "an event signature"),
			list("participants", "", address),
		),
		object("destination", `changes the members given; "" or [] removes one`,
			str("webhookURL", ""), str("webhookSecret", ""), list("emailTo", "", text), str("emailSubject", ""),
			str("slackWebhookURL", ""), str("slackChannel", ""), str("slackUsername", ""),
		),
	}
}

// notifyCheckParams returns the params of checkExpressions.
func notifyCheckParams() []ParamDescriptor {
	hash := ParamDescriptor{Type: ParamHash, Pattern: patternHash32}
	str := func(name, text string) ParamDescriptor { return described(optional(name, ParamString), text) }
	object := func(name, about string, fields ...ParamDescriptor) ParamDescriptor {
		p := described(optional(name, ParamObject), about)
		p.Fields = fields
		return p
	}
	requiredAddress := func(name string) ParamDescriptor {
		return patterned(required(name, ParamAddress), patternAddress)
	}
	optionalHash := func(name string) ParamDescriptor { return patterned(optional(name, ParamHash), patternHash32) }
	quantity := func(name string) ParamDescriptor {
		return described(patterned(optional(name, ParamString), patternQuantity), "a hex quantity")
	}
	return []ParamDescriptor{
		str("event", "the filter event signature"), str("condition", ""), str("payload", ""),
		object("log", "a sample log; not with transaction",
			requiredAddress("address"), each(optional("topics", ParamArray), hash),
			patterned(optional("data", ParamString), patternNotifyData),
			quantity("logIndex"), optionalHash("transactionHash")),
		object("transaction", "a sample transaction; not with log",
			requiredAddress("from"), patterned(optional("to", ParamAddress), patternAddress),
			optionalHash("hash"), quantity("value")),
		object("block", "the block of the sample",
			quantity("number"), quantity("timestamp"), optionalHash("hash")),
	}
}

func notifyV2Specs() []Spec {
	spec := func(name, summary string, access AccessMode, result *ResultSchema,
		builtin func(*Handler, context.Context, json.RawMessage) (interface{}, *Error),
		params ...ParamDescriptor) Spec {
		return Spec{Name: name, Summary: summary, Params: params, ParamStructure: ParamsByName,
			Access: access, Scope: middleware.ScopeNotifyWrite, ScopeSubject: notificationSubject,
			NoSnapshot: true, Protocols: []Protocol{ProtocolV2}, builtin: builtin, Result: result,
			Errors: []ErrorDescriptor{{Code: IndexIncomplete, Message: notificationsOffMessage}}}
	}
	id := func(name string) ParamDescriptor { return required(name, ParamString) }
	strList := func(name, text string) ParamDescriptor {
		return each(described(optional(name, ParamArray), text), ParamDescriptor{Type: ParamString})
	}
	eventTypes := func(required bool) ParamDescriptor {
		p := strList("eventTypes", "")
		p.Required, p.MinItems = required, 1
		return p
	}
	create := append([]ParamDescriptor{id("name"), id("type"), eventTypes(true)}, notifySettingParams()...)
	update := append([]ParamDescriptor{
		id("id"), described(optional("name", ParamString), "not empty"), eventTypes(false),
	}, notifySettingParams()...)

	createSpec := spec(methodNotifyCreateSetting, "Creates a notification setting.", AccessMutate,
		&notifySettingResult, (*Handler).notifyCreateSetting, create...)
	createSpec.Errors = append(createSpec.Errors,
		ErrorDescriptor{Code: LimitExceeded, Message: quotaExceededMessage})

	specs := []Spec{
		spec(methodNotifyListSettings, "Returns one page of the settings the key may see, in the order of their ids.",
			AccessRead, &notifySettingsResult, (*Handler).notifyListSettings,
			append([]ParamDescriptor{strList("types", "settings with one of these channels"),
				optional("enabled", ParamBoolean)}, pageParamsV2("settings")...)...),
		spec(methodNotifyGetSetting, "Returns a setting, or null when the key has none of the id.",
			AccessRead, &notifySettingOrNull, (*Handler).notifyGetSetting, id("id")),
		createSpec,
		spec(methodNotifyUpdateSetting, "Changes the members given of a setting. A member left out or null stays as it is.",
			AccessMutate, &notifySettingResult, (*Handler).notifyUpdateSetting, update...),
		spec(methodNotifyDeleteSetting, "Deletes a setting.", AccessMutate, &notifyDoneResult,
			(*Handler).notifyDeleteSetting, id("id")),
		spec(methodNotifyListNotifications,
			"Returns one page of the notifications of a setting, newest first. A page can be short or empty and still have a nextCursor.",
			AccessRead, &notifyListResult, (*Handler).notifyListNotifications,
			append([]ParamDescriptor{id("settingId"), strList("status", ""), strList("eventTypes", "")},
				pageParamsV2("notifications")...)...),
		spec(methodNotifyGetNotification, "Returns a notification, or null when the key has none of the id.",
			AccessRead, &notifyNotificationOrNull, (*Handler).notifyGetNotification, id("id")),
		spec(methodNotifyGetStats, "Returns the delivery counts of a setting, or null when the key has no setting of the id.",
			AccessRead, &notifyStatsOrNull, (*Handler).notifyGetStats, id("settingId")),
		spec(methodNotifyListDeliveryHistory, "Returns one page of the delivery attempts of a notification, in order.",
			AccessRead, &notifyHistoryResult, (*Handler).notifyListDeliveryHistory,
			append([]ParamDescriptor{id("notificationId")}, pageParamsV2("attempts")...)...),
		spec(methodNotifyTestSetting, "Sends a sample notification to the destinations of a setting.",
			AccessMutate, &notifyTestResultSchema, (*Handler).notifyTestSetting, id("id")),
		spec(methodNotifyRetry, "Queues a failed or cancelled notification for delivery again.", AccessMutate,
			&notifyNotificationResult, (*Handler).notifyRetryNotification, id("id")),
		spec(methodNotifyCancel, "Cancels a pending or retrying notification.", AccessMutate,
			&notifyNotificationResult, (*Handler).notifyCancelNotification, id("id")),
		spec(methodNotifyCheckExpressions,
			"Compiles a setting's expressions and evaluates them over a sample. Nothing is stored or sent.",
			AccessRead, &notifyCheckResult, (*Handler).notifyCheckExpressions, notifyCheckParams()...),
	}
	for i := range specs {
		sayNull(specs[i].Params)
	}
	return specs
}

// sayNull marks every optional param and member as one that takes null,
// which reads as left out.
func sayNull(params []ParamDescriptor) {
	for i := range params {
		params[i].Nullable = params[i].Nullable || !params[i].Required
		sayNull(params[i].Fields)
	}
}

// notifyView is the service as the calling key sees it.
func (h *Handler) notifyView(ctx context.Context) (notifications.Service, *Error) {
	if h.notifications == nil {
		return nil, notificationsOff()
	}
	return h.notificationsFor(ctx), nil
}

// notifyPager is the view with its paged lists.
type notifyPager interface {
	notifications.Service
	notifications.Pager
}

var (
	errNotifyPaging  = errors.New("the notification service cannot page")
	errNotifyNoCheck = errors.New("the notification service cannot check expressions")
	errNotifyNoTest  = errors.New("the delivery gave no result")
)

// notifyPage returns the view with its paged lists.
func (h *Handler) notifyPage(ctx context.Context) (notifyPager, *Error) {
	svc, rpcErr := h.notifyView(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	paged, ok := svc.(notifyPager)
	if !ok {
		return nil, h.notifyFailure(ctx, "failed to list", errNotifyPaging)
	}
	return paged, nil
}

// notifyFailure answers an error of the notification service.
func (h *Handler) notifyFailure(ctx context.Context, message string, err error) *Error {
	switch {
	case errors.Is(err, notifications.ErrBadCursor):
		return InvalidCursorError()
	case errors.Is(err, notifications.ErrQuotaExceeded):
		const message = quotaExceededMessage
		return NewError(LimitExceeded, message, nil)
	case errors.Is(err, notifications.ErrInvalidSetting):
		return invalidParams(servedErrorText(publicerror.Text(err)))
	}
	return notificationFailure(ctx, h.logger, message, err)
}

// notifyText reads an optional string; nil means left out or null.
func notifyText(raw json.RawMessage, name string) (*string, *Error) {
	if Given(raw) == nil {
		return nil, nil
	}
	s, rpcErr := readString(raw, name)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return &s, nil
}

// notifyRequired reads a string that must be given and not be empty.
func notifyRequired(raw json.RawMessage, name string) (string, *Error) {
	s, rpcErr := notifyText(raw, name)
	switch {
	case rpcErr != nil:
		return "", rpcErr
	case s == nil:
		return "", invalidParams("missing " + name)
	case *s == "":
		return "", invalidParams(name + " must not be empty")
	}
	return *s, nil
}

func notifyBool(raw json.RawMessage, name string) (*bool, *Error) {
	if Given(raw) == nil {
		return nil, nil
	}
	b, rpcErr := readBool(raw, name)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return &b, nil
}

// notifyList reads an optional array of strings; nil means left out or null.
// A value outside known is refused when known is given.
func notifyList[T ~string](raw json.RawMessage, name string, known []T) ([]T, *Error) {
	if Given(raw) == nil {
		return nil, nil
	}
	out := []T{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, invalidParams(name + " must be an array of strings")
	}
	for _, v := range out {
		if known != nil && !slices.Contains(known, v) {
			return nil, invalidParams(name + " holds a value that is not known")
		}
	}
	return out, nil
}

// notifyObject reads an optional object into req and reports whether it is
// given.
func notifyObject(raw json.RawMessage, name string, req any) (bool, *Error) {
	if Given(raw) == nil {
		return false, nil
	}
	if raw[0] != '{' || json.Unmarshal(raw, req) != nil {
		return false, invalidParams(name + " is not an object of the described members")
	}
	return true, nil
}

// notifyForms refuses a value that is not written as its pattern says.
func notifyForms(form *regexp.Regexp, name string, values ...string) *Error {
	for _, v := range values {
		if !form.MatchString(v) {
			return invalidParams(name + " must match " + form.String())
		}
	}
	return nil
}

// notifyHex reads an optional hex string of a form; "" means left out or
// null.
func notifyHex(raw json.RawMessage, name string, form *regexp.Regexp) (string, *Error) {
	s, rpcErr := notifyText(raw, name)
	if rpcErr != nil || s == nil {
		return "", rpcErr
	}
	return *s, notifyForms(form, name, *s)
}

// notifyDecimal reads an optional hex quantity as the decimal text the
// service takes.
func notifyDecimal(raw json.RawMessage, name string) (*string, *Error) {
	s, rpcErr := notifyText(raw, name)
	if rpcErr != nil || s == nil {
		return nil, rpcErr
	}
	n, err := hexutil.DecodeBig(*s)
	if err != nil {
		return nil, invalidParams(name + ` must be a hex quantity such as "0x1a", without leading zeros`)
	}
	decimal := n.String()
	return &decimal, nil
}

// applyNotifySetting sets the members given in req on setting. A member left
// out or null keeps what the setting has.
func applyNotifySetting(req *notifySettingReq, setting *notifications.NotificationSetting) *Error {
	enabled, rpcErr := notifyBool(req.Enabled, "enabled")
	if rpcErr != nil {
		return rpcErr
	}
	if enabled != nil {
		setting.Enabled = *enabled
	}
	for _, m := range []struct {
		name string
		raw  json.RawMessage
		set  func(string)
	}{
		{"delivery", req.Delivery, func(s string) { setting.Delivery = notifications.Delivery(s) }},
		{"payloadVersion", req.PayloadVersion, func(s string) {
			// "" is the default of version 2, not the stored form of v1.
			setting.PayloadVersion = cmp.Or(notifications.PayloadVersion(s), notifications.PayloadV2)
		}},
		{"condition", req.Condition, func(s string) { setting.Condition = s }},
		{"payload", req.Payload, func(s string) { setting.Payload = s }},
	} {
		value, rpcErr := notifyText(m.raw, m.name)
		if rpcErr != nil {
			return rpcErr
		}
		if value != nil {
			m.set(*value)
		}
	}
	channels, rpcErr := notifyList[notifications.NotificationType](req.Channels, "channels", nil)
	if rpcErr != nil {
		return rpcErr
	}
	if channels != nil {
		setting.Channels = channels
	}
	eventTypes, rpcErr := notifyList(req.EventTypes, "eventTypes", notifyEventTypes)
	if rpcErr != nil {
		return rpcErr
	}
	if eventTypes != nil {
		if len(eventTypes) == 0 {
			return invalidParams("eventTypes must not be empty")
		}
		for i, v := range eventTypes {
			if slices.Contains(eventTypes[:i], v) {
				return invalidParams("eventTypes holds a value twice")
			}
		}
		setting.EventTypes = eventTypes
	}
	if rpcErr := applyNotifyFilter(req.Filter, setting); rpcErr != nil {
		return rpcErr
	}
	return applyNotifyDestination(req.Destination, &setting.Destination)
}

// applyNotifyFilter replaces the filter of setting when one is given.
func applyNotifyFilter(raw json.RawMessage, setting *notifications.NotificationSetting) *Error {
	var req notifyFilterReq
	given, rpcErr := notifyObject(raw, "filter", &req)
	if rpcErr != nil || !given {
		return rpcErr
	}
	if rpcErr := notifyForms(notifyAddressForm, "filter.addresses", req.Addresses...); rpcErr != nil {
		return rpcErr
	}
	if rpcErr := notifyForms(notifyAddressForm, "filter.participants", req.Participants...); rpcErr != nil {
		return rpcErr
	}
	for _, position := range req.Topics {
		if rpcErr := notifyForms(notifyHashForm, "filter.topics", position...); rpcErr != nil {
			return rpcErr
		}
	}
	minValue, rpcErr := notifyDecimal(req.MinValue, "filter.minValue")
	if rpcErr != nil {
		return rpcErr
	}
	filter, err := notifications.FilterInput{Addresses: req.Addresses, Topics: req.Topics,
		MinValue: minValue, Event: req.Event, Participants: req.Participants}.Parse()
	if err != nil {
		return invalidParams(publicerror.Text(publicerror.Input(err)))
	}
	if noFilter(filter) {
		filter = nil
	}
	setting.Filter = filter
	return nil
}

// applyNotifyDestination changes the members given. The members no param
// sets (webhook headers, e-mail copies) stay.
func applyNotifyDestination(raw json.RawMessage, d *notifications.Destination) *Error {
	var req notifyDestinationReq
	if _, rpcErr := notifyObject(raw, "destination", &req); rpcErr != nil {
		return rpcErr
	}
	for _, m := range []struct {
		name string
		raw  json.RawMessage
		to   *string
	}{
		{"webhookURL", req.WebhookURL, &d.WebhookURL},
		{"webhookSecret", req.WebhookSecret, &d.WebhookSecret},
		{"emailSubject", req.EmailSubject, &d.EmailSubject},
		{"slackWebhookURL", req.SlackWebhookURL, &d.SlackWebhookURL},
		{"slackChannel", req.SlackChannel, &d.SlackChannel},
		{"slackUsername", req.SlackUsername, &d.SlackUsername},
	} {
		value, rpcErr := notifyText(m.raw, "destination."+m.name)
		if rpcErr != nil {
			return rpcErr
		}
		if value != nil {
			*m.to = *value
		}
	}
	emailTo, rpcErr := notifyList[string](req.EmailTo, "destination.emailTo", nil)
	if rpcErr != nil {
		return rpcErr
	}
	if emailTo != nil {
		d.EmailTo = emailTo
	}
	return nil
}

func (h *Handler) notifyCreateSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req notifySettingReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	name, rpcErr := notifyRequired(req.Name, "name")
	if rpcErr != nil {
		return nil, rpcErr
	}
	channel, rpcErr := notifyRequired(req.Type, "type")
	if rpcErr != nil {
		return nil, rpcErr
	}
	if Given(req.EventTypes) == nil {
		return nil, invalidParams("missing eventTypes")
	}
	setting := &notifications.NotificationSetting{Name: name, Type: notifications.NotificationType(channel),
		Enabled: true, PayloadVersion: notifications.PayloadV2}
	if rpcErr := applyNotifySetting(&req, setting); rpcErr != nil {
		return nil, rpcErr
	}
	svc, rpcErr := h.notifyView(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	created, err := svc.CreateSetting(ctx, setting)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to create setting", err)
	}
	return notifySettingOf(created), nil
}

// ownSetting returns the setting of the id that the key may change.
func (h *Handler) ownSetting(ctx context.Context, svc notifications.Service, id string) (*notifications.NotificationSetting, *Error) {
	setting, err := svc.GetSetting(ctx, id)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to get setting", err)
	}
	if setting == nil {
		return nil, invalidParams(settingNotFound)
	}
	return setting, nil
}

func (h *Handler) notifyUpdateSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req notifySettingReq
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	id, rpcErr := notifyRequired(req.ID, "id")
	if rpcErr != nil {
		return nil, rpcErr
	}
	name, rpcErr := notifyText(req.Name, "name")
	if rpcErr != nil {
		return nil, rpcErr
	}
	if name != nil && *name == "" {
		return nil, invalidParams("name must not be empty")
	}
	// The params are read before the setting is, so that a wrong one is
	// refused whatever the id names.
	if rpcErr := applyNotifySetting(&req, &notifications.NotificationSetting{}); rpcErr != nil {
		return nil, rpcErr
	}
	svc, rpcErr := h.notifyView(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	setting, rpcErr := h.ownSetting(ctx, svc, id)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if name != nil {
		setting.Name = *name
	}
	stored := setting.Destination
	if rpcErr := applyNotifySetting(&req, setting); rpcErr != nil {
		return nil, rpcErr
	}
	// Before the service verifies the destination, which already sends the
	// headers and a signature to it.
	if rpcErr := checkMovedWebhook(req.Destination, stored, setting.Destination.WebhookURL); rpcErr != nil {
		return nil, rpcErr
	}
	updated, err := svc.UpdateSetting(ctx, setting)
	if err != nil {
		return nil, h.settingFailure(ctx, svc, id, "failed to update setting", err)
	}
	return notifySettingOf(updated), nil
}

// settingFailure answers an error of a call made after the key's setting of
// the id was found: it may have been removed since.
func (h *Handler) settingFailure(ctx context.Context, svc notifications.Service, id, message string, err error) *Error {
	if setting, readErr := svc.GetSetting(ctx, id); readErr == nil && setting == nil {
		return invalidParams(settingNotFound)
	}
	return h.notifyFailure(ctx, message, err)
}

// notificationFailureOf is settingFailure for a notification.
func (h *Handler) notificationFailureOf(ctx context.Context, svc notifications.Service, id, message string, err error) *Error {
	if n, readErr := svc.GetNotification(ctx, id); readErr == nil && n == nil {
		return invalidParams(notificationNotFound)
	}
	return h.notifyFailure(ctx, message, err)
}

// checkMovedWebhook refuses a new webhook URL that would receive what was
// stored for the old one without the caller saying so. Hosts are shared, so
// any change of the URL counts.
func checkMovedWebhook(given json.RawMessage, stored notifications.Destination, url string) *Error {
	if url == stored.WebhookURL {
		return nil
	}
	if len(stored.WebhookHeaders) > 0 {
		return invalidParams("destination.webhookURL cannot be changed in version 2 while the setting has " +
			"webhook headers; create a new setting")
	}
	var req notifyDestinationReq
	if _, rpcErr := notifyObject(given, "destination", &req); rpcErr != nil {
		return rpcErr
	}
	if stored.WebhookSecret != "" && Given(req.WebhookSecret) == nil {
		return invalidParams(`destination.webhookSecret must be given with a new destination.webhookURL; ` +
			`"" removes it`)
	}
	return nil
}

// notifyByID reads the one id param of a method and returns the view.
func (h *Handler) notifyByID(ctx context.Context, params json.RawMessage, name string) (string, notifications.Service, *Error) {
	var req map[string]json.RawMessage
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return "", nil, rpcErr
	}
	id, rpcErr := notifyRequired(req[name], name)
	if rpcErr != nil {
		return "", nil, rpcErr
	}
	svc, rpcErr := h.notifyView(ctx)
	return id, svc, rpcErr
}

func (h *Handler) notifyGetSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	id, svc, rpcErr := h.notifyByID(ctx, params, "id")
	if rpcErr != nil {
		return nil, rpcErr
	}
	setting, err := svc.GetSetting(ctx, id)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to get setting", err)
	}
	if setting == nil {
		return nullResult(), nil
	}
	return notifySettingOf(setting), nil
}

func (h *Handler) notifyDeleteSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	id, svc, rpcErr := h.notifyByID(ctx, params, "id")
	if rpcErr != nil {
		return nil, rpcErr
	}
	if _, rpcErr := h.ownSetting(ctx, svc, id); rpcErr != nil {
		return nil, rpcErr
	}
	if err := svc.DeleteSetting(ctx, id); err != nil {
		return nil, h.settingFailure(ctx, svc, id, "failed to delete setting", err)
	}
	return true, nil
}

func (h *Handler) notifyTestSetting(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	id, svc, rpcErr := h.notifyByID(ctx, params, "id")
	if rpcErr != nil {
		return nil, rpcErr
	}
	if _, rpcErr := h.ownSetting(ctx, svc, id); rpcErr != nil {
		return nil, rpcErr
	}
	result, err := svc.TestSetting(ctx, id)
	// A delivery that failed has a result, which is what the test is for.
	if result == nil {
		if err == nil {
			err = errNotifyNoTest
		}
		return nil, h.settingFailure(ctx, svc, id, "failed to test setting", err)
	}
	text := result.Error
	if text == "" && err != nil {
		text = publicerror.Text(err)
	}
	out := notifyTestResult{Success: result.Success && err == nil, Error: optionalText(servedErrorText(text)),
		DeliveredAt: timeText(&result.DeliveredAt), DurationMs: result.Duration}
	if result.StatusCode != 0 {
		out.StatusCode = &result.StatusCode
	}
	return out, nil
}

func (h *Handler) notifyListSettings(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req struct {
		Types   json.RawMessage `json:"types"`
		Enabled json.RawMessage `json:"enabled"`
		After   json.RawMessage `json:"after"`
		Limit   json.RawMessage `json:"limit"`
	}
	if rpcErr := decodeOptionalParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	types, rpcErr := notifyList(req.Types, "types", notifyChannelTypes)
	if rpcErr != nil {
		return nil, rpcErr
	}
	enabled, rpcErr := notifyBool(req.Enabled, "enabled")
	if rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	list := listKey(methodNotifyListSettings, types, string(Given(req.Enabled)))
	if rpcErr := openCursor(&page, list); rpcErr != nil {
		return nil, rpcErr
	}
	svc, rpcErr := h.notifyPage(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	settings, next, err := svc.PageSettings(ctx, notifications.SettingsFilter{Types: types, Enabled: enabled},
		page.After, page.Limit)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to list settings", err)
	}
	out := make([]notifySetting, len(settings))
	for i, s := range settings {
		out[i] = notifySettingOf(s)
	}
	return listResult("settings", out, bindCursor(list, next)), nil
}

func (h *Handler) notifyListNotifications(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req struct {
		SettingID  json.RawMessage `json:"settingId"`
		Status     json.RawMessage `json:"status"`
		EventTypes json.RawMessage `json:"eventTypes"`
		After      json.RawMessage `json:"after"`
		Limit      json.RawMessage `json:"limit"`
	}
	if rpcErr := decodeOptionalParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	var filter notifications.NotificationsFilter
	var rpcErr *Error
	if filter.SettingID, rpcErr = notifyRequired(req.SettingID, "settingId"); rpcErr != nil {
		return nil, rpcErr
	}
	if filter.Status, rpcErr = notifyList(req.Status, "status", notifyStatuses); rpcErr != nil {
		return nil, rpcErr
	}
	if filter.EventTypes, rpcErr = notifyList(req.EventTypes, "eventTypes", notifyEventTypes); rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	key := listKey(methodNotifyListNotifications, filter.SettingID, filter.Status, filter.EventTypes)
	if rpcErr := openCursor(&page, key); rpcErr != nil {
		return nil, rpcErr
	}
	svc, rpcErr := h.notifyPage(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	list, next, err := svc.PageNotifications(ctx, filter, page.After, page.Limit)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to list notifications", err)
	}
	out := make([]notifyNotification, len(list))
	for i, n := range list {
		out[i] = notifyNotificationOf(n)
	}
	return listResult("notifications", out, bindCursor(key, next)), nil
}

func (h *Handler) notifyGetNotification(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	id, svc, rpcErr := h.notifyByID(ctx, params, "id")
	if rpcErr != nil {
		return nil, rpcErr
	}
	n, err := svc.GetNotification(ctx, id)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to get notification", err)
	}
	if n == nil {
		return nullResult(), nil
	}
	return notifyNotificationOf(n), nil
}

func (h *Handler) notifyGetStats(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	id, svc, rpcErr := h.notifyByID(ctx, params, "settingId")
	if rpcErr != nil {
		return nil, rpcErr
	}
	// The counts of an id without a setting are all zero in the store.
	setting, err := svc.GetSetting(ctx, id)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to get stats", err)
	}
	if setting == nil {
		return nullResult(), nil
	}
	stats, err := svc.GetStats(ctx, id)
	if err != nil {
		// A setting removed meanwhile has no counts, as an absent one.
		if setting, readErr := svc.GetSetting(ctx, id); readErr == nil && setting == nil {
			return nullResult(), nil
		}
		return nil, h.notifyFailure(ctx, "failed to get stats", err)
	}
	if stats == nil {
		return nullResult(), nil
	}
	out := notifyStats{SettingID: id, TotalSent: stats.TotalSent, TotalFailed: stats.TotalFailed,
		LastSentAt: timeText(stats.LastSentAt), LastFailedAt: timeText(stats.LastFailedAt)}
	if stats.TotalSent+stats.TotalFailed > 0 {
		out.SuccessRatePercent = &stats.SuccessRate
	}
	return out, nil
}

func (h *Handler) notifyListDeliveryHistory(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	var req struct {
		NotificationID json.RawMessage `json:"notificationId"`
		After          json.RawMessage `json:"after"`
		Limit          json.RawMessage `json:"limit"`
	}
	if rpcErr := DecodeParams(params, &req); rpcErr != nil {
		return nil, rpcErr
	}
	id, rpcErr := notifyRequired(req.NotificationID, "notificationId")
	if rpcErr != nil {
		return nil, rpcErr
	}
	page, rpcErr := ReadPage(req.After, req.Limit)
	if rpcErr != nil {
		return nil, rpcErr
	}
	list := listKey(methodNotifyListDeliveryHistory, id)
	if rpcErr := openCursor(&page, list); rpcErr != nil {
		return nil, rpcErr
	}
	svc, rpcErr := h.notifyPage(ctx)
	if rpcErr != nil {
		return nil, rpcErr
	}
	history, next, err := svc.PageDeliveryHistory(ctx, id, page.After, page.Limit)
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to get delivery history", err)
	}
	out := make([]notifyAttempt, len(history))
	for i, a := range history {
		out[i] = notifyAttemptOf(a)
	}
	return listResult("attempts", out, bindCursor(list, next)), nil
}

// notifyChange is a change of one notification and the states it is made in.
type notifyChange struct {
	failure string // the message of a server failure
	done    string // what the refusal says cannot be done
	from    []notifications.DeliveryStatus
	run     func(notifications.Service, context.Context, string) error
}

// changeNotification runs change on a notification the key may see and
// answers what is then stored.
func (h *Handler) changeNotification(ctx context.Context, params json.RawMessage, change notifyChange) (interface{}, *Error) {
	id, svc, rpcErr := h.notifyByID(ctx, params, "id")
	if rpcErr != nil {
		return nil, rpcErr
	}
	n, err := svc.GetNotification(ctx, id)
	if err != nil {
		return nil, h.notifyFailure(ctx, change.failure, err)
	}
	if n == nil {
		return nil, invalidParams(notificationNotFound)
	}
	if !slices.Contains(change.from, n.Status) {
		return nil, invalidParams(fmt.Sprintf("the notification cannot be %s: its status is %s", change.done, n.Status))
	}
	if err := change.run(svc, ctx, id); err != nil {
		return nil, h.notificationFailureOf(ctx, svc, id, change.failure, err)
	}
	if n, err = svc.GetNotification(ctx, id); err != nil {
		return nil, h.notifyFailure(ctx, change.failure, err)
	}
	if n == nil {
		return nil, invalidParams(notificationNotFound)
	}
	return notifyNotificationOf(n), nil
}

func (h *Handler) notifyRetryNotification(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return h.changeNotification(ctx, params, notifyChange{
		failure: "failed to retry notification", done: "retried",
		from: []notifications.DeliveryStatus{notifications.DeliveryStatusFailed, notifications.DeliveryStatusCancelled},
		run:  notifications.Service.RetryNotification,
	})
}

func (h *Handler) notifyCancelNotification(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	return h.changeNotification(ctx, params, notifyChange{
		failure: "failed to cancel notification", done: "cancelled",
		from: []notifications.DeliveryStatus{notifications.DeliveryStatusPending, notifications.DeliveryStatusRetrying},
		run:  notifications.Service.CancelNotification,
	})
}

func (h *Handler) notifyCheckExpressions(ctx context.Context, params json.RawMessage) (interface{}, *Error) {
	in, rpcErr := readExpressionCheck(params)
	if rpcErr != nil {
		return nil, rpcErr
	}
	if h.notifications == nil {
		return nil, notificationsOff()
	}
	checker, ok := h.notifications.(interface {
		CheckExpressions(notifications.ExpressionCheck) (*notifications.ExpressionCheckResult, error)
	})
	if !ok {
		return nil, h.notifyFailure(ctx, "failed to check expressions", errNotifyNoCheck)
	}
	result, err := checker.CheckExpressions(in)
	if notifications.IsSampleError(err) {
		return nil, invalidParams(publicerror.Text(publicerror.Input(err)))
	}
	if err != nil {
		return nil, h.notifyFailure(ctx, "failed to check expressions", err)
	}
	out := notifyCheck{Valid: result.Valid, Error: optionalText(result.Error),
		Result: result.Result, Decoded: result.Decoded}
	if in.Log != nil || in.Transaction != nil {
		out.Notify = &result.Notify
	}
	return out, nil
}

func readExpressionCheck(params json.RawMessage) (notifications.ExpressionCheck, *Error) {
	var in notifications.ExpressionCheck
	var req struct {
		Event       json.RawMessage `json:"event"`
		Condition   json.RawMessage `json:"condition"`
		Payload     json.RawMessage `json:"payload"`
		Log         json.RawMessage `json:"log"`
		Transaction json.RawMessage `json:"transaction"`
		Block       json.RawMessage `json:"block"`
	}
	if rpcErr := decodeOptionalParams(params, &req); rpcErr != nil {
		return in, rpcErr
	}
	for _, m := range []struct {
		name string
		raw  json.RawMessage
		to   *string
	}{{"event", req.Event, &in.Event}, {"condition", req.Condition, &in.Condition}, {"payload", req.Payload, &in.Payload}} {
		value, rpcErr := notifyText(m.raw, m.name)
		if rpcErr != nil {
			return in, rpcErr
		}
		if value != nil {
			*m.to = *value
		}
	}
	var rpcErr *Error
	if in.Log, rpcErr = readSampleLog(req.Log); rpcErr != nil {
		return in, rpcErr
	}
	if in.Transaction, rpcErr = readSampleTransaction(req.Transaction); rpcErr != nil {
		return in, rpcErr
	}
	in.Block, rpcErr = readSampleBlock(req.Block)
	return in, rpcErr
}

func readSampleLog(raw json.RawMessage) (*notifications.SampleLog, *Error) {
	var req struct {
		Address         json.RawMessage `json:"address"`
		Topics          []string        `json:"topics"`
		Data            json.RawMessage `json:"data"`
		LogIndex        json.RawMessage `json:"logIndex"`
		TransactionHash json.RawMessage `json:"transactionHash"`
	}
	given, rpcErr := notifyObject(raw, "log", &req)
	if rpcErr != nil || !given {
		return nil, rpcErr
	}
	address, rpcErr := notifyRequired(req.Address, "log.address")
	if rpcErr != nil {
		return nil, rpcErr
	}
	if rpcErr := notifyForms(notifyAddressForm, "log.address", address); rpcErr != nil {
		return nil, rpcErr
	}
	if rpcErr := notifyForms(notifyHashForm, "log.topics", req.Topics...); rpcErr != nil {
		return nil, rpcErr
	}
	out := &notifications.SampleLog{Address: address, Topics: req.Topics}
	if out.Data, rpcErr = notifyHex(req.Data, "log.data", notifyDataForm); rpcErr != nil {
		return nil, rpcErr
	}
	if out.TransactionHash, rpcErr = notifyHex(req.TransactionHash, "log.transactionHash", notifyHashForm); rpcErr != nil {
		return nil, rpcErr
	}
	if Given(req.LogIndex) != nil {
		if out.Index, rpcErr = readQuantity(req.LogIndex, "log.logIndex"); rpcErr != nil {
			return nil, rpcErr
		}
	}
	return out, nil
}

func readSampleTransaction(raw json.RawMessage) (*notifications.SampleTransaction, *Error) {
	var req struct {
		Hash  json.RawMessage `json:"hash"`
		From  json.RawMessage `json:"from"`
		To    json.RawMessage `json:"to"`
		Value json.RawMessage `json:"value"`
	}
	given, rpcErr := notifyObject(raw, "transaction", &req)
	if rpcErr != nil || !given {
		return nil, rpcErr
	}
	from, rpcErr := notifyRequired(req.From, "transaction.from")
	if rpcErr != nil {
		return nil, rpcErr
	}
	value, rpcErr := notifyDecimal(req.Value, "transaction.value")
	if rpcErr != nil {
		return nil, rpcErr
	}
	if rpcErr := notifyForms(notifyAddressForm, "transaction.from", from); rpcErr != nil {
		return nil, rpcErr
	}
	out := &notifications.SampleTransaction{From: from}
	if out.To, rpcErr = notifyHex(req.To, "transaction.to", notifyAddressForm); rpcErr != nil {
		return nil, rpcErr
	}
	if out.Hash, rpcErr = notifyHex(req.Hash, "transaction.hash", notifyHashForm); rpcErr != nil {
		return nil, rpcErr
	}
	if value != nil {
		out.Value = *value
	}
	return out, nil
}

func readSampleBlock(raw json.RawMessage) (*notifications.SampleBlock, *Error) {
	var req struct {
		Number    json.RawMessage `json:"number"`
		Timestamp json.RawMessage `json:"timestamp"`
		Hash      json.RawMessage `json:"hash"`
	}
	given, rpcErr := notifyObject(raw, "block", &req)
	if rpcErr != nil || !given {
		return nil, rpcErr
	}
	out := &notifications.SampleBlock{}
	if out.Hash, rpcErr = notifyHex(req.Hash, "block.hash", notifyHashForm); rpcErr != nil {
		return nil, rpcErr
	}
	for _, m := range []struct {
		name string
		raw  json.RawMessage
		to   *uint64
	}{{"block.number", req.Number, &out.Number}, {"block.timestamp", req.Timestamp, &out.Time}} {
		if Given(m.raw) == nil {
			continue
		}
		if *m.to, rpcErr = readQuantity(m.raw, m.name); rpcErr != nil {
			return nil, rpcErr
		}
	}
	return out, nil
}

// decodeOptionalParams reads the params of a method all of whose members may
// be left out, params itself included.
func decodeOptionalParams(params json.RawMessage, req any) *Error {
	if len(params) == 0 || Given(params) == nil {
		return nil
	}
	return DecodeParams(params, req)
}
