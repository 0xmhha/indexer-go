package port

// StoreError marks an error of the store's own machinery: its driver, disk or
// connection. The storage adapters attach it where they reach the driver, so
// that the APIs answer a fixed text instead of the cause (which names hosts,
// paths, tables or statements). Error keeps the cause's text for logs, and
// errors.Is and errors.As see the cause. The sentinels of this package,
// not-found results of the drivers and ended contexts are never marked.
type StoreError struct{ Cause error }

// Error returns the cause's text.
func (e *StoreError) Error() string { return e.Cause.Error() }

// Unwrap returns the driver's error.
func (e *StoreError) Unwrap() error { return e.Cause }
