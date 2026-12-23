// Package urlredact removes secrets from node URLs before they reach logs,
// status responses and error messages. Many RPC providers put the API key in
// the user information, the path or the query of the URL.
package urlredact

import (
	"errors"
	"net/url"
	"strings"
)

// Placeholder replaces a URL that cannot be reduced to a scheme and host.
const Placeholder = "<redacted>"

// URL returns only the scheme and host (with port) of raw. It returns
// "<redacted>" when raw does not parse or has no host.
func URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return Placeholder
	}
	return u.Scheme + "://" + u.Host
}

// Error returns err with the URL of its first *url.Error, and of the
// *url.Errors that one was caused by, replaced by URL's result, in the message
// and in the wrapped *url.Error. The cause of the innermost
// *url.Error stays reachable through errors.Is and errors.As. Errors without
// a *url.Error, and nil, are returned unchanged. Wrappers around the
// *url.Error contribute their text but are not kept in the chain.
func Error(err error) error {
	var ue *url.Error
	if err == nil || !errors.As(err, &ue) {
		return err
	}
	redacted := URL(ue.URL)
	clean := &url.Error{Op: ue.Op, URL: redacted, Err: Error(ue.Err)}
	msg := strings.ReplaceAll(err.Error(), ue.Error(), clean.Error())
	if ue.URL != "" {
		msg = strings.ReplaceAll(msg, ue.URL, redacted)
	}
	return &redactedError{msg: msg, err: clean}
}

type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }
