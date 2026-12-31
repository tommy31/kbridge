package controller

import (
	"errors"
	"testing"
	"time"

	"kbridge/internal/engine"
)

// TestDecideRequeue covers how each kind of sync outcome is requeued.
func TestDecideRequeue(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		want  requeue
		delay time.Duration
	}{
		{"success", nil, requeueSuccess, 0},
		{"permanent error", &permanentError{reason: "X", err: errors.New("x")}, requeueTerminal, 0},
		{"terminal API error", &engine.APIError{Status: 409}, requeueTerminal, 0},
		{"Retry-After from the provider", &engine.APIError{Status: 429, Retryable: true, RetryAfter: 7 * time.Second}, requeueRetryAfter, 7 * time.Second},
		{"retryable API error without Retry-After", &engine.APIError{Status: 503, Retryable: true}, requeueBackoff, 0},
		{"create refused with Retry-After", &refusalError{err: &engine.APIError{Status: 429, Retryable: true, RetryAfter: 3 * time.Second}}, requeueRetryAfter, 3 * time.Second},
		{"create refused without Retry-After", &refusalError{err: &engine.APIError{Status: 429, Retryable: true}}, requeueBackoff, 0},
		{"transient error", errors.New("connection reset"), requeueBackoff, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, delay := decideRequeue(tt.err)
			if got != tt.want || delay != tt.delay {
				t.Fatalf("decideRequeue() = %v, %v, want %v, %v", got, delay, tt.want, tt.delay)
			}
		})
	}
}
