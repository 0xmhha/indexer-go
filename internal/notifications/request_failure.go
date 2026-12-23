package notifications

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/url"

	"github.com/0xmhha/indexer-go/internal/publicerror"
	"github.com/0xmhha/indexer-go/internal/urlredact"
)

// unanswered is the error of a delivery request that got no answer, as a
// client may read it: the scheme and host of the setting's URL and what
// failed. The text is also stored and logged, and the path of a webhook URL
// can be a credential. The cause names resolved addresses, which only the log
// has.
func unanswered(err error) error {
	var request *url.Error
	if !errors.As(err, &request) {
		return err
	}
	return publicerror.Described(fmt.Sprintf("%s %q: %s", request.Op, urlredact.URL(request.URL), failureReason(request.Err)), err)
}

// failureReason says why a request got no answer without naming an address.
func failureReason(err error) string {
	var (
		network net.Error
		lookup  *net.DNSError
		op      *net.OpError
		cert    *tls.CertificateVerificationError
	)
	switch {
	case errors.Is(err, errBlockedDestination):
		return errBlockedDestination.Error()
	case errors.Is(err, context.Canceled):
		return context.Canceled.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timed out"
	case errors.As(err, &lookup):
		return "the host could not be resolved"
	case errors.As(err, &cert):
		return "the certificate was not accepted"
	case errors.As(err, &op) && op.Op == "dial":
		return "connection failed"
	default:
		return "no answer"
	}
}
