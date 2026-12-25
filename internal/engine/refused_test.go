package engine

import (
	"errors"
	"fmt"
	"testing"
)

func TestRefused(t *testing.T) {
	refusal := &APIError{Status: 400, Message: "already exists"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"first request refused", &stepError{op: "create", label: "create", index: 0, err: refusal}, true},
		{"refusal wrapped by a caller", fmt.Errorf("sync: %w", &stepError{index: 0, err: refusal}), true},
		{"later step refused, after an accepted request", &stepError{index: 1, err: refusal}, false},
		{"refusal polled by the wait of the first step", &stepError{index: 0, err: fmt.Errorf("wait: %w", refusal)}, false},
		{"client error the provider asks to retry", &stepError{index: 0, err: &APIError{Status: 429, Retryable: true}}, false},
		{"server error, which does not tell what it did", &stepError{index: 0, err: &APIError{Status: 500}}, false},
		{"network error", &stepError{index: 0, err: errors.New("connection reset")}, false},
		{"error outside a step", refusal, false},
		{"no error", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Refused(tc.err); got != tc.want {
				t.Errorf("Refused() = %v, want %v", got, tc.want)
			}
		})
	}
	err := &stepError{op: "create", label: "post", index: 0, err: refusal}
	if err.Error() != "create step post: HTTP 400: already exists" || !errors.Is(err, error(refusal)) {
		t.Errorf("stepError = %q, unwrapping to %v", err, errors.Unwrap(err))
	}
}
