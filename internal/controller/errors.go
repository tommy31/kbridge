package controller

import (
	"errors"
	"fmt"
	"time"

	"kbridge/internal/engine"
)

// permanentError is a failure that retrying soon cannot fix.
type permanentError struct {
	reason string
	err    error
}

// Condition reasons shared by several permanent errors.
const (
	reasonCredentials    = "CredentialsError"
	reasonSecret         = "SecretError"
	reasonProviderConfig = "ProviderConfigError"
	// reasonAdoption marks an adopt annotation that kbridge cannot follow without guessing.
	reasonAdoption = "AdoptionError"
	// reasonCreatePending marks a create whose outcome is unknown, for an object that only its identifier can find.
	reasonCreatePending = "CreatePending"
	// reasonCreateRejected marks a create that the provider refused before it changed anything.
	reasonCreateRejected = "CreateRejected"
)

// permanent builds a permanentError with a formatted message.
func permanent(reason, format string, args ...any) error {
	return &permanentError{reason: reason, err: fmt.Errorf(format, args...)}
}

// Error implements the error interface.
func (e *permanentError) Error() string { return e.err.Error() }

// Unwrap lets errors.As reach the wrapped error.
func (e *permanentError) Unwrap() error { return e.err }

// refusalError is a create that the provider refused with a retryable status before it stored anything. The sync
// is retried like any retryable API error, and the condition reason marks the create as refused.
type refusalError struct{ err error }

// Error implements the error interface.
func (e *refusalError) Error() string { return e.err.Error() }

// Unwrap lets errors.As reach the API error.
func (e *refusalError) Unwrap() error { return e.err }

// reasonOf maps an error to a condition reason.
func reasonOf(err error) string {
	var perm *permanentError
	var refusal *refusalError
	var apiErr *engine.APIError
	switch {
	case errors.As(err, &perm):
		return perm.reason
	case errors.As(err, &refusal):
		return reasonCreateRejected
	case errors.As(err, &apiErr):
		return "APIError"
	}
	return "ReconcileError"
}

// requeue is how a sync is requeued after its outcome.
type requeue string

const (
	// requeueSuccess follows a sync that succeeded: the next sync waits for the drift interval.
	requeueSuccess requeue = "Success"
	// requeueTerminal follows a permanent error, or an API error that retrying cannot fix: the next sync waits for the drift interval.
	requeueTerminal requeue = "Terminal"
	// requeueRetryAfter follows a retryable API error that the provider answered with a Retry-After delay.
	requeueRetryAfter requeue = "RetryAfter"
	// requeueBackoff follows any other error, which the controller-runtime backoff retries.
	requeueBackoff requeue = "Backoff"
)

// decideRequeue chooses how a sync that ended with err is requeued, and returns the provider delay when there is one.
// The rules, in order:
//   - no error is a success;
//   - a permanent error, or an API error that is not retryable, is terminal;
//   - a retryable API error with a Retry-After delay waits for that delay;
//   - any other error is retried with the backoff.
func decideRequeue(err error) (requeue, time.Duration) {
	var perm *permanentError
	var apiErr *engine.APIError
	switch {
	case err == nil:
		return requeueSuccess, 0
	case errors.As(err, &perm), errors.As(err, &apiErr) && !apiErr.Retryable:
		return requeueTerminal, 0
	case errors.As(err, &apiErr) && apiErr.RetryAfter > 0:
		return requeueRetryAfter, apiErr.RetryAfter
	}
	return requeueBackoff, 0
}
