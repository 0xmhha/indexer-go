package graphql

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/0xmhha/indexer-go/internal/verification"
)

// Extension codes of the refusals of verifyContract.
const (
	codeAlreadyVerified     = "ALREADY_VERIFIED"
	codeAlreadyPending      = "ALREADY_PENDING"
	codeTooManyPending      = "TOO_MANY_PENDING"
	codeVerificationTimeout = "VERIFICATION_TIMEOUT"
)

// responseWriteMargin is how long the response of a verification may still be
// written after its time budget ended.
const responseWriteMargin = 10 * time.Second

// verificationRefusal is a refused verification with its code.
type verificationRefusal struct {
	err  error
	code string
}

func (e verificationRefusal) Error() string { return e.err.Error() }

// Extensions implements gqlerrors.ExtendedError.
func (e verificationRefusal) Extensions() map[string]interface{} {
	return map[string]interface{}{"code": e.code}
}

// verificationTimeoutError says the time budget of a request ran out.
type verificationTimeoutError struct{ limit time.Duration }

func (e verificationTimeoutError) Error() string {
	return fmt.Sprintf("verification took too long (limit %s); this verification was not stored", e.limit)
}

// Extensions implements gqlerrors.ExtendedError.
func (verificationTimeoutError) Extensions() map[string]interface{} {
	return map[string]interface{}{"code": codeVerificationTimeout}
}

// verifyBudget is the time one request has for all its verifyContract fields,
// counted from the first that runs.
type verifyBudget struct {
	limit time.Duration

	mu sync.Mutex // the executor may outlive the request's handler
	// response moves the write deadline; nil without an HTTP response or
	// once the handler returned.
	response *http.ResponseController
	deadline time.Time // zero until the first verification
}

type verifyBudgetKey struct{}

func newVerifyBudget(limit time.Duration, response *http.ResponseController) *verifyBudget {
	if limit <= 0 {
		limit = verification.SyncTimeout(0)
	}
	return &verifyBudget{limit: limit, response: response}
}

// verifyBudgetFrom is the request's budget, or a new one for an execution
// without an HTTP request.
func verifyBudgetFrom(ctx context.Context, limit time.Duration) *verifyBudget {
	if b, ok := ctx.Value(verifyBudgetKey{}).(*verifyBudget); ok {
		return b
	}
	return newVerifyBudget(limit, nil)
}

// bound returns ctx ending at the budget's deadline. The first call starts the
// budget and moves the response's write deadline past it: the server's write
// timeout is shorter than a compile may take.
func (b *verifyBudget) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.deadline.IsZero() {
		b.deadline = time.Now().Add(b.limit)
		if b.response != nil {
			// A writer without deadlines (a test recorder) has none to move.
			_ = b.response.SetWriteDeadline(b.deadline.Add(responseWriteMargin))
		}
	}
	return context.WithDeadline(ctx, b.deadline)
}

// close detaches the response: its handler is returning.
func (b *verifyBudget) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.response = nil
}
