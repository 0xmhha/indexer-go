package jsonrpc

// The results of the notify_* methods of version 2: own types apart from the
// stored ones, so that no stored member is served unless it is named here,
// and their schemas. A webhook secret, a Slack webhook URL, the values of
// webhook headers and a destination's answer are never written.

import (
	"encoding/json"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/0xmhha/indexer-go/internal/notifications"
	"github.com/0xmhha/indexer-go/internal/urlredact"
)

type notifySetting struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Channels       []string          `json:"channels"`
	Enabled        bool              `json:"enabled"`
	CreatedAt      *string           `json:"createdAt"`
	UpdatedAt      *string           `json:"updatedAt"`
	EventTypes     []string          `json:"eventTypes"`
	Filter         *notifyFilter     `json:"filter"`
	Destination    notifyDestination `json:"destination"`
	Owner          *string           `json:"owner"`
	Delivery       string            `json:"delivery"`
	PayloadVersion string            `json:"payloadVersion"`
	Condition      *string           `json:"condition"`
	Payload        *string           `json:"payload"`
}

type notifyFilter struct {
	Addresses    []string   `json:"addresses"`
	Topics       [][]string `json:"topics"`
	MinValue     *string    `json:"minValue"`
	Event        *string    `json:"event"`
	Participants []string   `json:"participants"`
}

type notifyDestination struct {
	HasWebhookURL      bool     `json:"hasWebhookURL"`
	WebhookOrigin      *string  `json:"webhookOrigin"`
	HasWebhookSecret   bool     `json:"hasWebhookSecret"`
	WebhookHeaderNames []string `json:"webhookHeaderNames"`
	EmailTo            []string `json:"emailTo"`
	EmailCC            []string `json:"emailCC"`
	EmailSubject       *string  `json:"emailSubject"`
	HasSlackWebhookURL bool     `json:"hasSlackWebhookURL"`
	SlackWebhookOrigin *string  `json:"slackWebhookOrigin"`
	SlackChannel       *string  `json:"slackChannel"`
	SlackUsername      *string  `json:"slackUsername"`
}

type notifyNotification struct {
	ID             string         `json:"id"`
	SettingID      string         `json:"settingId"`
	Type           string         `json:"type"`
	EventType      string         `json:"eventType"`
	Status         string         `json:"status"`
	FailedAttempts int            `json:"failedAttempts"`
	NextRetryAt    *string        `json:"nextRetryAt"`
	CreatedAt      *string        `json:"createdAt"`
	SentAt         *string        `json:"sentAt"`
	Error          *string        `json:"error"`
	Payload        *notifyPayload `json:"payload"`
}

type notifyPayload struct {
	PayloadVersion string            `json:"payloadVersion"`
	ChainID        *string           `json:"chainId"`
	BlockNumber    string            `json:"blockNumber"`
	BlockHash      string            `json:"blockHash"`
	Timestamp      *string           `json:"timestamp"`
	EventType      string            `json:"eventType"`
	Data           json.RawMessage   `json:"data"`
	Decoded        map[string]string `json:"decoded"`
	Result         json.RawMessage   `json:"result,omitempty"`
}

type notifyAttempt struct {
	Attempt     int     `json:"attempt"`
	RecordedAt  *string `json:"recordedAt"`
	Success     bool    `json:"success"`
	StatusCode  *int    `json:"statusCode"`
	Error       *string `json:"error"`
	DeliveredAt *string `json:"deliveredAt"`
	DurationMs  *int64  `json:"durationMs"`
}

type notifyTestResult struct {
	Success     bool    `json:"success"`
	StatusCode  *int    `json:"statusCode"`
	Error       *string `json:"error"`
	DeliveredAt *string `json:"deliveredAt"`
	DurationMs  int64   `json:"durationMs"`
}

type notifyStats struct {
	SettingID          string   `json:"settingId"`
	TotalSent          int64    `json:"totalSent"`
	TotalFailed        int64    `json:"totalFailed"`
	LastSentAt         *string  `json:"lastSentAt"`
	LastFailedAt       *string  `json:"lastFailedAt"`
	SuccessRatePercent *float64 `json:"successRatePercent"`
}

type notifyCheck struct {
	Valid   bool              `json:"valid"`
	Notify  *bool             `json:"notify"`
	Error   *string           `json:"error"`
	Result  json.RawMessage   `json:"result,omitempty"`
	Decoded map[string]string `json:"decoded,omitempty"`
}

// optionalText is s, or nil when it is empty.
func optionalText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// timeText writes t as RFC 3339 in UTC, nil when there is none.
func timeText(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}

// stringsOf is values as a list that is never null.
func stringsOf[T ~string](values []T) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = string(v)
	}
	return out
}

var urlInText = regexp.MustCompile(`https?://[^\s"']+`)

// slackStatusPrefix begins the error of a refused Slack delivery, which goes
// on with what Slack answered.
const slackStatusPrefix = "slack returned status "

// servedErrorText is a stored or delivery error text as version 2 answers it:
// without the destination's answer, and with URLs reduced to scheme and host.
func servedErrorText(text string) string {
	if i := strings.Index(text, slackStatusPrefix); i >= 0 {
		if end := strings.IndexByte(text[i:], ':'); end >= 0 {
			text = text[:i+end]
		}
	}
	return urlInText.ReplaceAllStringFunc(text, urlredact.URL)
}

// originOf is the scheme, host and port of a destination URL, nil without one. The
// path and query of a webhook URL may hold a token.
func originOf(raw string) *string {
	if raw == "" {
		return nil
	}
	origin := urlredact.URL(raw)
	return &origin
}

func notifySettingOf(s *notifications.NotificationSetting) notifySetting {
	d := s.Destination
	headers := make([]string, 0, len(d.WebhookHeaders))
	for name := range d.WebhookHeaders {
		headers = append(headers, name)
	}
	slices.Sort(headers)
	out := notifySetting{
		ID: s.ID, Name: s.Name, Type: string(s.Type), Channels: stringsOf(s.Channels), Enabled: s.Enabled,
		CreatedAt: timeText(&s.CreatedAt), UpdatedAt: timeText(&s.UpdatedAt),
		EventTypes: stringsOf(s.EventTypes), Filter: notifyFilterOf(s.Filter),
		Destination: notifyDestination{
			HasWebhookURL: d.WebhookURL != "", WebhookOrigin: originOf(d.WebhookURL),
			HasWebhookSecret:   d.WebhookSecret != "",
			WebhookHeaderNames: headers, EmailTo: stringsOf(d.EmailTo), EmailCC: stringsOf(d.EmailCC),
			EmailSubject: optionalText(d.EmailSubject), HasSlackWebhookURL: d.SlackWebhookURL != "",
			SlackWebhookOrigin: originOf(d.SlackWebhookURL),
			SlackChannel:       optionalText(d.SlackChannel), SlackUsername: optionalText(d.SlackUsername),
		},
		Owner: optionalText(s.Owner), Delivery: string(s.Delivery), PayloadVersion: string(s.PayloadVersion),
		Condition: optionalText(s.Condition), Payload: optionalText(s.Payload),
	}
	if out.Delivery == "" {
		out.Delivery = string(notifications.DeliveryDurable)
	}
	if out.PayloadVersion == "" {
		out.PayloadVersion = string(notifications.PayloadV1)
	}
	return out
}

// noFilter reports whether f restricts nothing, which is answered and stored
// as no filter.
func noFilter(f *notifications.NotifyFilter) bool {
	return f == nil || len(f.Addresses)+len(f.Topics)+len(f.Participants)+len(f.ContractTypes) == 0 &&
		f.MinValue == nil && f.Event == ""
}

func notifyFilterOf(f *notifications.NotifyFilter) *notifyFilter {
	if noFilter(f) {
		return nil
	}
	out := &notifyFilter{Addresses: []string{}, Topics: [][]string{}, Participants: []string{},
		Event: optionalText(f.Event)}
	for _, a := range f.Addresses {
		out.Addresses = append(out.Addresses, LowerAddress(a))
	}
	for _, a := range f.Participants {
		out.Participants = append(out.Participants, LowerAddress(a))
	}
	for _, position := range f.Topics {
		options := []string{}
		for _, h := range position {
			options = append(options, strings.ToLower(h.Hex()))
		}
		out.Topics = append(out.Topics, options)
	}
	// Version 1 stores any text; one that is no integer matches nothing and
	// is no quantity.
	if f.MinValue != nil {
		if n, ok := new(big.Int).SetString(*f.MinValue, 10); ok {
			s := SignedQuantity(n)
			out.MinValue = &s
		}
	}
	return out
}

func notifyNotificationOf(n *notifications.Notification) notifyNotification {
	out := notifyNotification{
		ID: n.ID, SettingID: n.SettingID, Type: string(n.Type), EventType: string(n.EventType),
		Status: string(n.Status), FailedAttempts: n.RetryCount,
		CreatedAt: timeText(&n.CreatedAt), SentAt: timeText(n.SentAt),
		Error: optionalText(servedErrorText(n.Error)),
	}
	if n.Status == notifications.DeliveryStatusPending || n.Status == notifications.DeliveryStatusRetrying {
		out.NextRetryAt = timeText(n.NextRetry)
	}
	if p := n.Payload; p != nil {
		out.Payload = &notifyPayload{
			PayloadVersion: string(p.PayloadVersion), BlockNumber: Quantity(p.BlockNumber),
			BlockHash: strings.ToLower(p.BlockHash.Hex()), Timestamp: timeText(&p.Timestamp),
			EventType: string(p.EventType), Data: p.Data, Decoded: p.Decoded, Result: p.Result,
		}
		if out.Payload.PayloadVersion == "" {
			out.Payload.PayloadVersion = string(notifications.PayloadV1)
		}
		if p.ChainID != 0 {
			id := Quantity(p.ChainID)
			out.Payload.ChainID = &id
		}
	}
	return out
}

func notifyAttemptOf(h *notifications.DeliveryHistory) notifyAttempt {
	out := notifyAttempt{Attempt: h.Attempt, RecordedAt: timeText(&h.Timestamp)}
	if r := h.Result; r != nil {
		out.Success = r.Success
		if r.StatusCode != 0 {
			out.StatusCode = &r.StatusCode
		}
		out.Error = optionalText(servedErrorText(r.Error))
		out.DeliveredAt = timeText(&r.DeliveredAt)
		out.DurationMs = &r.Duration
	}
	return out
}

// The schemas. No result names the values a string takes, so that a new
// channel, event or status is no change of the document.
var (
	textResult    = stringResult("")
	integerResult = ResultSchema{Type: ResultInteger}
	numberResult  = ResultSchema{Type: ResultNumber}
	textsResult   = arrayResult(textResult)
	textMapResult = ResultSchema{Type: ResultObject, AdditionalProperties: &ResultSchema{Type: ResultString}}

	optionalTextResult    = nullableResult(textResult)
	optionalIntegerResult = nullableResult(integerResult)

	notifySettingResult = objectResult(
		always("id", textResult),
		always("name", textResult),
		always("type", textResult),
		told(always("channels", textsResult), "further channels besides type"),
		always("enabled", booleanResult),
		told(always("createdAt", optionalTextResult), "RFC 3339 in UTC"),
		always("updatedAt", optionalTextResult),
		always("eventTypes", textsResult),
		always("filter", nullableResult(objectResult(
			always("addresses", arrayResult(addressResult)),
			always("topics", arrayResult(arrayResult(hashResult))),
			always("minValue", nullableResult(stringResult(ResultPatternSignedQuantity))),
			always("event", optionalTextResult),
			always("participants", arrayResult(addressResult)),
		))),
		always("destination", objectResult(
			told(always("hasWebhookURL", booleanResult), "the path and query of the URL are never answered"),
			told(always("webhookOrigin", optionalTextResult), "scheme, host and port of the webhook URL"),
			told(always("hasWebhookSecret", booleanResult), "the secret is never answered"),
			told(always("webhookHeaderNames", textsResult), "the values are never answered"),
			always("emailTo", textsResult),
			always("emailCC", textsResult),
			always("emailSubject", optionalTextResult),
			told(always("hasSlackWebhookURL", booleanResult), "the URL is a secret and is never answered"),
			told(always("slackWebhookOrigin", optionalTextResult), "scheme, host and port of the Slack webhook URL"),
			always("slackChannel", optionalTextResult),
			always("slackUsername", optionalTextResult),
		)),
		always("owner", optionalTextResult),
		always("delivery", textResult),
		always("payloadVersion", textResult),
		always("condition", optionalTextResult),
		always("payload", optionalTextResult),
	)

	notifyNotificationResult = objectResult(
		always("id", textResult),
		always("settingId", textResult),
		always("type", textResult),
		always("eventType", textResult),
		always("status", textResult),
		told(always("failedAttempts", integerResult), "failed attempts since creation or the last retry"),
		always("nextRetryAt", optionalTextResult),
		always("createdAt", optionalTextResult),
		always("sentAt", optionalTextResult),
		always("error", optionalTextResult),
		always("payload", nullableResult(objectResult(
			always("payloadVersion", textResult),
			always("chainId", nullableResult(quantityResult)),
			always("blockNumber", quantityResult),
			always("blockHash", hashResult),
			always("timestamp", optionalTextResult),
			always("eventType", textResult),
			told(always("data", ResultSchema{}), "the event, in the form payloadVersion names"),
			always("decoded", nullableResult(textMapResult)),
			sometimes("result", ResultSchema{}),
		))),
	)

	notifyAttemptResult = objectResult(
		always("attempt", integerResult),
		always("recordedAt", optionalTextResult),
		always("success", booleanResult),
		always("statusCode", optionalIntegerResult),
		always("error", optionalTextResult),
		always("deliveredAt", optionalTextResult),
		always("durationMs", optionalIntegerResult),
	)

	notifyTestResultSchema = objectResult(
		always("success", booleanResult),
		always("statusCode", optionalIntegerResult),
		always("error", optionalTextResult),
		always("deliveredAt", optionalTextResult),
		always("durationMs", integerResult),
	)

	notifyStatsResult = objectResult(
		always("settingId", textResult),
		always("totalSent", integerResult),
		always("totalFailed", integerResult),
		always("lastSentAt", optionalTextResult),
		always("lastFailedAt", optionalTextResult),
		told(always("successRatePercent", nullableResult(numberResult)), "null when nothing was delivered or failed"),
	)

	notifyCheckResult = objectResult(
		always("valid", booleanResult),
		told(always("notify", nullableResult(booleanResult)), "null when no sample was given"),
		always("error", optionalTextResult),
		sometimes("result", ResultSchema{}),
		sometimes("decoded", textMapResult),
	)

	notifyDoneResult         = booleanResult
	notifySettingOrNull      = nullableResult(notifySettingResult)
	notifyNotificationOrNull = nullableResult(notifyNotificationResult)
	notifyStatsOrNull        = nullableResult(notifyStatsResult)
	notifySettingsResult     = listSchema("settings", notifySettingResult)
	notifyListResult         = listSchema("notifications", notifyNotificationResult)
	notifyHistoryResult      = listSchema("attempts", notifyAttemptResult)
)
