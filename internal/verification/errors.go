package verification

import "errors"

// The refusals of a verification. Their texts are what a GraphQL client reads.
var (
	// ErrNotConfigured: the service has no verifier.
	ErrNotConfigured = errors.New("contract verifier is not configured")
	// ErrAlreadyVerified: the stored record of a contract is never replaced.
	ErrAlreadyVerified = errors.New("contract source code already verified")
	// ErrAlreadyPending: the address has a verification that has not finished.
	ErrAlreadyPending = errors.New("a verification is already pending for this address")
	// ErrTooManyPending: the bound of pending verifications is reached.
	ErrTooManyPending = errors.New("too many pending verifications, retry later")
	// ErrClosed: the service is shutting down.
	ErrClosed = errors.New("service shutting down")
)

// The errors below keep their cause for the log (LogError). Their Error texts
// are what a client may read.

// CheckError says the store could not tell whether a contract is verified.
type CheckError struct{ Err error }

func (e *CheckError) Error() string { return "failed to check contract verification" }

// Unwrap returns the store's error.
func (e *CheckError) Unwrap() error { return e.Err }

// FixedText tells publicerror that Error is what a client reads.
func (e *CheckError) FixedText() {}

// VerifyError says the verifier failed, or the verification was cancelled.
type VerifyError struct{ Err error }

func (e *VerifyError) Error() string { return "verification failed: " + PublicCause(e.Err) }

// Unwrap returns the verifier's error.
func (e *VerifyError) Unwrap() error { return e.Err }

// FixedText tells publicerror that Error is what a client reads.
func (e *VerifyError) FixedText() {}

// MismatchError says the verifier answered that the source does not verify.
type MismatchError struct {
	// Err is the verifier's reason; nil when it gave none.
	Err error
}

func (e *MismatchError) Error() string {
	if e.Err == nil {
		return "verification failed: bytecode mismatch"
	}
	return "verification failed: " + PublicCause(e.Err)
}

// Unwrap returns the verifier's reason.
func (e *MismatchError) Unwrap() error { return e.Err }

// FixedText tells publicerror that Error is what a client reads.
func (e *MismatchError) FixedText() {}

// StoreError says the record of a successful verification was not stored.
type StoreError struct{ Err error }

func (e *StoreError) Error() string { return "failed to store verification" }

// Unwrap returns the store's error.
func (e *StoreError) Unwrap() error { return e.Err }

// FixedText tells publicerror that Error is what a client reads.
func (e *StoreError) FixedText() {}
