package notifications

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/pkg/events"
)

// TestUnansweredDestinationNamesWhatTheCallerGave: a destination that does
// not answer is reported with the scheme and host of the setting's URL: not with the
// address it resolved to, nor with the path, which can be a credential.
func TestUnansweredDestinationNamesWhatTheCallerGave(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	require.NoError(t, listener.Close())
	host := "http://localhost:" + port
	destination := host + "/placeholder-path"

	for name, allowPrivate := range map[string]bool{"refused": true, "blocked": false} {
		t.Run(name, func(t *testing.T) {
			handler := NewWebhookHandler(&WebhookConfig{AllowPrivateDestinations: allowPrivate, VerifyDestinations: true}, zap.NewNop())
			setting := &NotificationSetting{Destination: Destination{WebhookURL: destination, SlackWebhookURL: destination}}
			slack := NewSlackHandler(&SlackConfig{AllowPrivateDestinations: allowPrivate}, zap.NewNop())
			notification := &Notification{ID: "1", Type: NotificationTypeWebhook, Payload: &EventPayload{}}

			var texts []string
			for _, deliver := range []Handler{handler, slack} {
				result, err := deliver.Deliver(context.Background(), notification, setting)
				require.Error(t, err)
				texts = append(texts, result.Error, publicerror.Text(err))
				assert.Contains(t, publicerror.Log(err).Error(), "dial", "the cause stays for the log")
				assert.NotContains(t, publicerror.Log(err).Error(), "placeholder")
			}
			err := handler.VerifyDestination(context.Background(), setting)
			require.Error(t, err)
			texts = append(texts, publicerror.Text(err))

			for _, text := range texts {
				assert.Contains(t, text, host)
				assert.NotContains(t, text, "placeholder")
				address := strings.ReplaceAll(text, host, "")
				assert.NotContains(t, address, "127.0.0.1")
				assert.NotContains(t, address, "::1")
				assert.NotContains(t, address, "dial")
			}
		})
	}
}

// TestFailureReasonNamesNoAddress: the kinds of failure a caller can act on
// have their own text.
func TestFailureReasonNamesNoAddress(t *testing.T) {
	refused := &net.OpError{Op: "dial", Err: errors.New("placeholder address")}
	for want, err := range map[string]error{
		"timed out":                        &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded},
		"context canceled":                 fmt.Errorf("get: %w", context.Canceled),
		"the host could not be resolved":   &net.OpError{Op: "dial", Err: &net.DNSError{Name: "placeholder", Server: "placeholder"}},
		"the certificate was not accepted": &tls.CertificateVerificationError{Err: errors.New("placeholder")},
		"connection failed":                refused,
		"no answer":                        errors.New("placeholder"),
		errBlockedDestination.Error():      &net.OpError{Op: "dial", Err: errBlockedDestination},
	} {
		assert.Equal(t, want, failureReason(err))
	}
}

// TestUntrustedCertificateIsNamed: a destination with a certificate of an
// unknown authority.
func TestUntrustedCertificateIsNamed(t *testing.T) {
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	handler := NewWebhookHandler(&WebhookConfig{AllowPrivateDestinations: true}, zap.NewNop())
	result, err := handler.Deliver(context.Background(), &Notification{ID: "1", Type: NotificationTypeWebhook, Payload: &EventPayload{}},
		&NotificationSetting{Destination: Destination{WebhookURL: server.URL}})
	require.Error(t, err)
	assert.Contains(t, result.Error, "the certificate was not accepted")
	assert.Contains(t, publicerror.Log(err).Error(), "x509", "the cause stays for the log")
}

// TestMailServerFailureIsNotAnswered: the mail server is the operator's, so
// the caller does not read where it is or what it said; the log does.
func TestMailServerFailureIsNotAnswered(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	core, logs := observer.New(zap.WarnLevel)
	handler := NewEmailHandler(&EmailConfig{SMTPHost: "127.0.0.1", SMTPPort: port, FromAddress: "from@example.com", RateLimitPerMinute: 10}, zap.New(core))
	result, err := handler.Deliver(context.Background(), &Notification{ID: "1", Type: NotificationTypeEmail, Payload: &EventPayload{}},
		&NotificationSetting{Destination: Destination{EmailTo: []string{"to@example.com"}}})
	require.Error(t, err)
	assert.Equal(t, "failed to send email: internal error", result.Error)
	require.Equal(t, 1, logs.Len())
	assert.Contains(t, logs.All()[0].ContextMap()["error"], "127.0.0.1")
}

// TestPermanentFailureLogsItsCause: the stored and served text is short; the
// warning tells the operator what happened.
func TestPermanentFailureLogsItsCause(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	cfg := DefaultConfig()
	cfg.Retry.MaxAttempts = 1
	svc := NewService(cfg, newMockStorage(), events.NewEventBus(1, 1), zap.New(core))
	request := &url.Error{Op: "Post", URL: "https://hooks.example.com/placeholder", Err: &net.OpError{Op: "dial", Err: errors.New("refused by 192.0.2.1")}}
	notification := &Notification{ID: "1", SettingID: "s", Type: NotificationTypeWebhook}
	svc.handleDeliveryFailure(notification, nil, unanswered(request))
	assert.Equal(t, `Post "https://hooks.example.com": connection failed`, notification.Error)
	entries := logs.FilterMessage("notification delivery failed permanently").All()
	require.Len(t, entries, 1)
	assert.Contains(t, entries[0].ContextMap()["error"], "refused by 192.0.2.1")
	assert.NotContains(t, entries[0].ContextMap()["error"], "placeholder")
}
