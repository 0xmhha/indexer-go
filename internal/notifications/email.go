package notifications

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/0xmhha/indexer-go/internal/publicerror"
)

// EmailHandler handles email notification delivery.
type EmailHandler struct {
	config    *EmailConfig
	logger    *zap.Logger
	templates map[string]*template.Template
	mu        sync.RWMutex

	// Rate limiting
	rateLimiter *rateLimiter

	// dialTimeout and sessionTimeout override smtpDialTimeout and
	// smtpSessionTimeout when positive (a seam for tests).
	dialTimeout    time.Duration
	sessionTimeout time.Duration
}

// rateLimiter implements a simple token bucket rate limiter.
type rateLimiter struct {
	mu        sync.Mutex
	tokens    int
	maxTokens int
	lastTime  time.Time
	interval  time.Duration
}

func newRateLimiter(ratePerMinute int) *rateLimiter {
	return &rateLimiter{
		tokens:    ratePerMinute,
		maxTokens: ratePerMinute,
		lastTime:  time.Now(),
		interval:  time.Minute,
	}
}

func (r *rateLimiter) allow() bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	elapsed := now.Sub(r.lastTime)

	// Refill tokens based on elapsed time
	if elapsed >= r.interval {
		r.tokens = r.maxTokens
		r.lastTime = now
	} else {
		refill := int(float64(r.maxTokens) * elapsed.Seconds() / r.interval.Seconds())
		r.tokens += refill
		if r.tokens > r.maxTokens {
			r.tokens = r.maxTokens
		}
		r.lastTime = now
	}

	if r.tokens > 0 {
		r.tokens--
		return true
	}
	return false
}

// NewEmailHandler creates a new email handler.
func NewEmailHandler(config *EmailConfig, logger *zap.Logger) *EmailHandler {
	if config == nil {
		config = &EmailConfig{
			Enabled:            false,
			SMTPPort:           587,
			UseTLS:             true,
			MaxRecipients:      10,
			RateLimitPerMinute: 60,
		}
	}

	rateLimit := config.RateLimitPerMinute
	if rateLimit <= 0 {
		rateLimit = 60
	}

	return &EmailHandler{
		config:      config,
		logger:      logger.Named("email"),
		templates:   make(map[string]*template.Template),
		rateLimiter: newRateLimiter(rateLimit),
	}
}

// Type returns the notification type.
func (h *EmailHandler) Type() NotificationType {
	return NotificationTypeEmail
}

// Validate validates an email notification setting.
func (h *EmailHandler) Validate(setting *NotificationSetting) error {
	if len(setting.Destination.EmailTo) == 0 {
		return fmt.Errorf("at least one email recipient is required")
	}

	totalRecipients := len(setting.Destination.EmailTo) + len(setting.Destination.EmailCC)
	if totalRecipients > h.config.MaxRecipients {
		return fmt.Errorf("too many recipients: %d (max: %d)", totalRecipients, h.config.MaxRecipients)
	}

	if err := validateEmailSubject(setting.Destination.EmailSubject); err != nil {
		return err
	}

	// Validate email format
	for _, email := range setting.Destination.EmailTo {
		if !isValidEmail(email) {
			return fmt.Errorf("invalid email address: %s", email)
		}
	}
	for _, email := range setting.Destination.EmailCC {
		if !isValidEmail(email) {
			return fmt.Errorf("invalid CC email address: %s", email)
		}
	}

	return nil
}

// Limits of the values that end up in message headers.
const (
	// maxEmailAddressLen is the longest address SMTP allows (RFC 5321).
	maxEmailAddressLen = 254
	// maxEmailSubjectLen bounds a setting's own subject.
	maxEmailSubjectLen = 200
	// headerForbidden are characters no header value may contain: a line
	// break would start a new header (or the body), NUL is never valid.
	headerForbidden = "\r\n\x00"
)

// isValidEmail reports whether email is one plain address (no display
// name, no list, no control characters) of a valid length.
func isValidEmail(email string) bool {
	if len(email) > maxEmailAddressLen || strings.ContainsAny(email, headerForbidden) {
		return false
	}
	// Needs content before the @ and a dot with content after it.
	at := strings.Index(email, "@")
	if at < 1 {
		return false
	}
	dot := strings.LastIndex(email[at:], ".")
	if dot < 1 || dot >= len(email[at:])-1 {
		return false
	}
	// Exactly one address, written as the bare address.
	parsed, err := mail.ParseAddress(strings.TrimSpace(email))
	return err == nil && parsed.Address == strings.TrimSpace(email)
}

// validateEmailSubject refuses subjects that could end the header line.
func validateEmailSubject(subject string) error {
	if strings.ContainsAny(subject, headerForbidden) {
		return fmt.Errorf("email subject must not contain line breaks or NUL")
	}
	if len(subject) > maxEmailSubjectLen {
		return fmt.Errorf("email subject is too long: %d bytes (max: %d)", len(subject), maxEmailSubjectLen)
	}
	return nil
}

// Deliver delivers an email notification.
func (h *EmailHandler) Deliver(ctx context.Context, notification *Notification, setting *NotificationSetting) (*DeliveryResult, error) {
	start := time.Now()
	result := &DeliveryResult{
		DeliveredAt: start,
	}

	// Check rate limit
	if !h.rateLimiter.allow() {
		result.Success = false
		result.Error = "rate limit exceeded"
		result.Duration = time.Since(start).Milliseconds()
		return result, fmt.Errorf("rate limit exceeded")
	}

	// Build email message
	subject := h.buildSubject(notification, setting)
	body, err := h.buildBody(notification, setting)
	if err != nil {
		result.Success = false
		result.Error = fmt.Sprintf("failed to build email body: %v", err)
		result.Duration = time.Since(start).Milliseconds()
		return result, err
	}

	// Prepare email
	msg, err := h.buildMessage(setting.Destination.EmailTo, setting.Destination.EmailCC, subject, body)
	if err != nil {
		result.Success = false
		result.Error = fmt.Sprintf("failed to build email message: %v", err)
		result.Duration = time.Since(start).Milliseconds()
		return result, err
	}

	// Send email
	err = h.sendMail(ctx, setting.Destination.EmailTo, setting.Destination.EmailCC, msg)
	result.Duration = time.Since(start).Milliseconds()

	if err != nil {
		result.Success = false
		result.Error = fmt.Sprintf("failed to send email: %s", publicerror.Text(err))
		h.logger.Warn("email delivery failed",
			zap.String("notification_id", notification.ID),
			zap.Error(err))
		return result, err
	}

	result.Success = true
	h.logger.Debug("email delivered successfully",
		zap.String("notification_id", notification.ID),
		zap.Int64("duration_ms", result.Duration))

	return result, nil
}

// buildSubject builds the email subject.
func (h *EmailHandler) buildSubject(notification *Notification, setting *NotificationSetting) string {
	if setting.Destination.EmailSubject != "" {
		return setting.Destination.EmailSubject
	}

	switch notification.EventType {
	case EventTypeBlock:
		return fmt.Sprintf("[Indexer] New Block #%d", notification.Payload.BlockNumber)
	case EventTypeTransaction:
		return fmt.Sprintf("[Indexer] New Transaction in Block #%d", notification.Payload.BlockNumber)
	case EventTypeLog:
		return fmt.Sprintf("[Indexer] Event Log in Block #%d", notification.Payload.BlockNumber)
	default:
		return fmt.Sprintf("[Indexer] %s Notification", notification.EventType)
	}
}

// buildBody builds the email body.
func (h *EmailHandler) buildBody(notification *Notification, setting *NotificationSetting) (string, error) {
	// Try to get a template for this event type
	h.mu.RLock()
	tmpl, ok := h.templates[string(notification.EventType)]
	h.mu.RUnlock()

	if ok {
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, notification); err != nil {
			return "", err
		}
		return buf.String(), nil
	}

	// Use default template
	return h.buildDefaultBody(notification)
}

// emailDataPreview is how much of a version 2 payload's data the default
// body prints.
const emailDataPreview = 64 << 10

// buildDefaultBody builds the default email body.
func (h *EmailHandler) buildDefaultBody(notification *Notification) (string, error) {
	var buf bytes.Buffer

	buf.WriteString("<!DOCTYPE html>\n<html>\n<head>\n")
	buf.WriteString("<style>\n")
	buf.WriteString("body { font-family: Arial, sans-serif; margin: 20px; }\n")
	buf.WriteString(".header { background: #2563eb; color: white; padding: 20px; border-radius: 8px 8px 0 0; }\n")
	buf.WriteString(".content { background: #f3f4f6; padding: 20px; border-radius: 0 0 8px 8px; }\n")
	buf.WriteString(".data { background: white; padding: 15px; margin-top: 15px; border-radius: 4px; }\n")
	buf.WriteString("pre { background: #1f2937; color: #f9fafb; padding: 15px; border-radius: 4px; overflow-x: auto; }\n")
	buf.WriteString(".footer { margin-top: 20px; font-size: 12px; color: #6b7280; }\n")
	buf.WriteString("</style>\n</head>\n<body>\n")

	buf.WriteString("<div class=\"header\">\n")
	fmt.Fprintf(&buf, "<h2>%s Event</h2>\n", notification.EventType)
	buf.WriteString("</div>\n")

	buf.WriteString("<div class=\"content\">\n")
	fmt.Fprintf(&buf, "<p><strong>Block Number:</strong> %d</p>\n", notification.Payload.BlockNumber)
	fmt.Fprintf(&buf, "<p><strong>Block Hash:</strong> %s</p>\n", notification.Payload.BlockHash.Hex())
	fmt.Fprintf(&buf, "<p><strong>Timestamp:</strong> %s</p>\n", notification.Payload.Timestamp.UTC().Format(time.RFC3339))

	buf.WriteString("<div class=\"data\">\n")
	buf.WriteString("<h3>Event Data</h3>\n")

	// Pretty print JSON data
	var prettyJSON bytes.Buffer
	data := string(notification.Payload.Data)
	if err := json.Indent(&prettyJSON, notification.Payload.Data, "", "  "); err == nil {
		data = prettyJSON.String()
	}
	cut := false
	if notification.Payload.PayloadVersion == PayloadV2 && len(data) > emailDataPreview {
		// A version 2 body can be a whole block or receipt. ToValidUTF8
		// drops a character the cut split.
		data, cut = strings.ToValidUTF8(data[:emailDataPreview], ""), true
	}
	buf.WriteString("<pre>")
	buf.WriteString(template.HTMLEscapeString(data))
	buf.WriteString("</pre>\n")
	if cut {
		fmt.Fprintf(&buf, "<p>Event data cut after %d KiB.</p>\n", emailDataPreview>>10)
	}

	buf.WriteString("</div>\n")
	buf.WriteString("</div>\n")

	buf.WriteString("<div class=\"footer\">\n")
	fmt.Fprintf(&buf, "<p>Notification ID: %s</p>\n", notification.ID)
	buf.WriteString("<p>Generated by Indexer Notification Service</p>\n")
	buf.WriteString("</div>\n")

	buf.WriteString("</body>\n</html>")

	return buf.String(), nil
}

// buildMessage builds the MIME email message.
func (h *EmailHandler) buildMessage(to, cc []string, subject, body string) ([]byte, error) {
	var msg bytes.Buffer

	fromName := h.config.FromName
	if fromName == "" {
		fromName = "Indexer"
	}

	// Second line of defence after registration: nothing that reaches a
	// header may carry a line break.
	headerValues := append(append([]string{fromName, h.config.FromAddress, subject}, to...), cc...)
	for _, v := range headerValues {
		if strings.ContainsAny(v, headerForbidden) {
			return nil, fmt.Errorf("email header value contains a line break or NUL")
		}
	}

	// Headers
	fmt.Fprintf(&msg, "From: %s <%s>\r\n", fromName, h.config.FromAddress)
	fmt.Fprintf(&msg, "To: %s\r\n", strings.Join(to, ", "))
	if len(cc) > 0 {
		fmt.Fprintf(&msg, "Cc: %s\r\n", strings.Join(cc, ", "))
	}
	fmt.Fprintf(&msg, "Subject: %s\r\n", mime.QEncoding.Encode("UTF-8", subject))
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	msg.WriteString("\r\n")

	// Body
	msg.WriteString(body)

	return msg.Bytes(), nil
}

// SMTP time limits. A server that accepts a connection and goes silent must
// not hold a delivery goroutine.
const (
	// smtpDialTimeout bounds connecting (and the TLS handshake).
	smtpDialTimeout = 10 * time.Second
	// smtpSessionTimeout bounds the whole session after connecting.
	smtpSessionTimeout = 30 * time.Second
)

// sendMail sends the email via SMTP. The session ends at the earlier of
// ctx's deadline and smtpSessionTimeout, and when ctx is cancelled.
func (h *EmailHandler) sendMail(ctx context.Context, to, cc []string, msg []byte) (err error) {
	// When ctx ended, the connection was closed under the read or write
	// that was blocked (context.AfterFunc below), and that call reports a
	// closed connection: say that ctx ended.
	defer func() {
		if err != nil && ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
			err = fmt.Errorf("%w: %w", ctx.Err(), err)
		}
	}()
	addr := fmt.Sprintf("%s:%d", h.config.SMTPHost, h.config.SMTPPort)
	host := h.config.SMTPHost
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	// Combine all recipients
	recipients := make([]string, 0, len(to)+len(cc))
	recipients = append(recipients, to...)
	recipients = append(recipients, cc...)

	var auth smtp.Auth
	if h.config.SMTPUsername != "" {
		auth = smtp.PlainAuth("", h.config.SMTPUsername, h.config.SMTPPassword, h.config.SMTPHost)
	}

	dialLimit, sessionLimit := smtpDialTimeout, smtpSessionTimeout
	if h.dialTimeout > 0 {
		dialLimit = h.dialTimeout
	}
	if h.sessionTimeout > 0 {
		sessionLimit = h.sessionTimeout
	}
	dialCtx, cancelDial := context.WithTimeout(ctx, dialLimit)
	defer cancelDial()
	netDialer := &net.Dialer{Timeout: dialLimit}
	var conn net.Conn
	if h.config.UseTLS {
		conn, err = (&tls.Dialer{NetDialer: netDialer, Config: tlsConfig}).DialContext(dialCtx, "tcp", addr)
	} else {
		conn, err = netDialer.DialContext(dialCtx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}
	defer func() { _ = conn.Close() }()

	deadline := time.Now().Add(sessionLimit)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("failed to set deadline: %w", err)
	}
	// A cancelled context ends a blocked read or write at once.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("failed to create client: %w", err)
	}
	defer func() { _ = client.Close() }()

	// Without implicit TLS, upgrade when the server offers STARTTLS (as
	// smtp.SendMail does).
	if !h.config.UseTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(tlsConfig); err != nil {
				return fmt.Errorf("failed to start TLS: %w", err)
			}
		}
	}
	return h.sendSession(client, auth, recipients, msg)
}

// sendSession runs authentication, MAIL, RCPT and DATA on a connected client.
func (h *EmailHandler) sendSession(client *smtp.Client, auth smtp.Auth, recipients []string, msg []byte) error {
	// Authenticate
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("authentication failed: %w", err)
		}
	}

	// Set sender
	if err := client.Mail(h.config.FromAddress); err != nil {
		return fmt.Errorf("failed to set sender: %w", err)
	}

	// Add recipients
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("failed to add recipient %s: %w", rcpt, err)
		}
	}

	// Send message body
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("failed to get data writer: %w", err)
	}

	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("failed to write message: %w", err)
	}

	if err := w.Close(); err != nil {
		return fmt.Errorf("failed to close data writer: %w", err)
	}

	return client.Quit()
}

// LoadTemplate loads an email template from string.
func (h *EmailHandler) LoadTemplate(name, templateStr string) error {
	tmpl, err := template.New(name).Parse(templateStr)
	if err != nil {
		return err
	}

	h.mu.Lock()
	h.templates[name] = tmpl
	h.mu.Unlock()

	return nil
}
