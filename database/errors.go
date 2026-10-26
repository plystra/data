package database

import "errors"

// StatementError identifies a failed statement within an executing plan.
// Err is normalized by the backend before wrapping; it contains no driver payload.
// Validation, acquisition, transaction start and commit errors have no statement ID.
type StatementError struct {
	StatementID string
	Err         error
}

func (err *StatementError) Error() string { return err.Err.Error() }
func (err *StatementError) Unwrap() error { return err.Err }

var (
	// ErrInvalidPlan means that a plan cannot be executed safely.
	ErrInvalidPlan = errors.New("invalid database plan")
	// ErrUnavailable means that the selected database Resource is not ready.
	ErrUnavailable = errors.New("database unavailable")
	// ErrNotFound means that an asserted single-row lookup returned no row.
	ErrNotFound = errors.New("database not found")
	// ErrConflict is a normalized uniqueness or exclusion conflict.
	ErrConflict = errors.New("database conflict")
	// ErrForeignKey is a normalized foreign-key violation.
	ErrForeignKey = errors.New("database foreign-key violation")
	// ErrConcurrent is a normalized serialization or deadlock failure.
	ErrConcurrent = errors.New("database concurrent mutation")
	// ErrTimeout means the database operation exceeded its context deadline.
	ErrTimeout = errors.New("database timeout")
	// ErrResourceExhausted means that a bounded backend resource or capacity
	// limit has been reached.
	ErrResourceExhausted = errors.New("database resource exhausted")
	// ErrResultUnknown means commit acknowledgement was not determined.
	ErrResultUnknown = errors.New("database result unknown")
	// ErrBackend is a safe catch-all for backend failures.
	ErrBackend = errors.New("database backend failure")
)
