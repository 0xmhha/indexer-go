package notifications

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func injectionTestHandler(cfg EmailConfig) *EmailHandler {
	if cfg.FromAddress == "" {
		cfg.FromAddress = "indexer@example.com"
	}
	if cfg.MaxRecipients == 0 {
		cfg.MaxRecipients = 10
	}
	return NewEmailHandler(&cfg, zap.NewNop())
}

func TestEmailValidateRejectsHeaderInjection(t *testing.T) {
	h := injectionTestHandler(EmailConfig{})
	long := strings.Repeat("a", 250) + "@example.com"
	tests := []struct {
		name    string
		dest    Destination
		wantErr bool
	}{
		{"plain", Destination{EmailTo: []string{"user@example.com"}, EmailSubject: "Alert"}, false},
		{"utf-8 subject", Destination{EmailTo: []string{"user@example.com"}, EmailSubject: "블록 알림"}, false},
		{"crlf to", Destination{EmailTo: []string{"victim@example.com\r\nBcc: attacker@evil.example"}}, true},
		{"lf to", Destination{EmailTo: []string{"victim@example.com\nBcc: attacker@evil.example"}}, true},
		{"cr to", Destination{EmailTo: []string{"victim@example.com\rBcc: a@evil.example"}}, true},
		{"nul to", Destination{EmailTo: []string{"victim@example.com\x00"}}, true},
		{"display name to", Destination{EmailTo: []string{"Victim <victim@example.com>"}}, true},
		{"comma list to", Destination{EmailTo: []string{"a@example.com, b@example.com"}}, true},
		{"empty to", Destination{EmailTo: []string{""}}, true},
		{"too long to", Destination{EmailTo: []string{long}}, true},
		{"crlf cc", Destination{EmailTo: []string{"u@example.com"}, EmailCC: []string{"c@example.com\r\nX: y"}}, true},
		{"display name cc", Destination{EmailTo: []string{"u@example.com"}, EmailCC: []string{"C <c@example.com>"}}, true},
		{"crlf subject", Destination{EmailTo: []string{"u@example.com"}, EmailSubject: "Hi\r\nBcc: attacker@evil.example"}, true},
		{"lf subject", Destination{EmailTo: []string{"u@example.com"}, EmailSubject: "Hi\nX: y"}, true},
		{"nul subject", Destination{EmailTo: []string{"u@example.com"}, EmailSubject: "Hi\x00"}, true},
		{"too long subject", Destination{EmailTo: []string{"u@example.com"}, EmailSubject: strings.Repeat("s", 201)}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := h.Validate(&NotificationSetting{Type: NotificationTypeEmail, Destination: tc.dest})
			if tc.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestBuildMessageRejectsCRLF(t *testing.T) {
	ok := []string{"u@example.com"}
	tests := []struct {
		name     string
		fromName string
		to, cc   []string
		subject  string
	}{
		{"from name", "Evil\r\nBcc: a@evil.example", ok, nil, "s"},
		{"subject", "", ok, nil, "s\r\nBcc: a@evil.example"},
		{"subject lf", "", ok, nil, "s\nX: y"},
		{"to", "", []string{"u@example.com\r\nBcc: a@evil.example"}, nil, "s"},
		{"cc", "", ok, []string{"c@example.com\nX: y"}, "s"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := injectionTestHandler(EmailConfig{FromName: tc.fromName})
			msg, err := h.buildMessage(tc.to, tc.cc, tc.subject, "body")
			assert.Error(t, err)
			assert.Nil(t, msg)
		})
	}
}

func TestBuildMessageEncodesSubject(t *testing.T) {
	h := injectionTestHandler(EmailConfig{})
	msg, err := h.buildMessage([]string{"u@example.com"}, nil, "블록 알림", "body")
	require.NoError(t, err)
	assert.Contains(t, string(msg), "Subject: =?UTF-8?q?")
}
