package notifications

import (
	"fmt"
	"net/http"
	"strings"

	"go.uber.org/zap"
)

// defaultSignatureHeader is the signature header when the configuration
// names none.
const defaultSignatureHeader = "X-Signature-256"

// reservedHeaders are headers a webhook setting's custom headers may not
// set: the delivery sets them itself, and a receiver relies on them (the
// webhook id for de-duplication, the signature for authenticity).
var reservedHeaders = map[string]bool{
	"Content-Type":      true,
	"Content-Length":    true,
	"Host":              true,
	"User-Agent":        true,
	"Transfer-Encoding": true,
	"Connection":        true,
	"X-Event-Type":      true,
}

// reservedHeaderPrefix covers the X-Webhook-* family (X-Webhook-ID, ...).
const reservedHeaderPrefix = "X-Webhook-"

// reservedWebhookHeader reports whether name may not be set by a setting's
// custom headers. signatureHeader is the configured signature header name
// ("" for the default).
func reservedWebhookHeader(name, signatureHeader string) bool {
	canon := http.CanonicalHeaderKey(strings.TrimSpace(name))
	if signatureHeader == "" {
		signatureHeader = defaultSignatureHeader
	}
	return reservedHeaders[canon] ||
		strings.HasPrefix(canon, reservedHeaderPrefix) ||
		canon == http.CanonicalHeaderKey(signatureHeader)
}

// validateWebhookHeaders refuses custom headers that are reserved, have a
// name that is not an HTTP token, or carry control characters in the value.
func validateWebhookHeaders(headers map[string]string, signatureHeader string) error {
	for name, value := range headers {
		if name == "" || !validHeaderName(name) {
			return fmt.Errorf("webhook header name %q is not valid", name)
		}
		if reservedWebhookHeader(name, signatureHeader) {
			return fmt.Errorf("webhook header %q is reserved", name)
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return fmt.Errorf("webhook header %q has a value with control characters", name)
		}
	}
	return nil
}

// validHeaderName reports whether name consists of HTTP token characters.
func validHeaderName(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// applyCustomHeaders sets a setting's custom headers on req. Reserved
// headers are skipped (settings stored before registration refused them);
// only their names are logged, never values.
func applyCustomHeaders(req *http.Request, headers map[string]string, signatureHeader string, logger *zap.Logger) {
	for name, value := range headers {
		if reservedWebhookHeader(name, signatureHeader) {
			logger.Warn("webhook custom header is reserved and was skipped", zap.String("header", name))
			continue
		}
		req.Header.Set(name, value)
	}
}
