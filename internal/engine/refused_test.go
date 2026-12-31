package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"kbridge/internal/outbound"
)

func TestRefused(t *testing.T) {
	refusal := &APIError{Status: 400, Message: "already exists"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"first request refused", &stepError{op: "create", label: "create", err: refusal}, true},
		{"refusal wrapped by a caller", fmt.Errorf("sync: %w", &stepError{err: refusal}), true},
		{"request refused after reads only", &stepError{label: "create", err: refusal}, true},
		{"request that could not be built, before any write", &stepError{err: &unsentError{err: errors.New("body: no such key")}}, true},
		{"later step refused, after an accepted write", &stepError{wrote: true, err: refusal}, false},
		{"request that could not be built, after a write", &stepError{wrote: true, err: &unsentError{err: errors.New("body: no such key")}}, false},
		{"refusal polled by the wait of the first step", &stepError{err: fmt.Errorf("wait: %w", refusal)}, false},
		{"client error the provider asks to retry", &stepError{err: &APIError{Status: 429, Retryable: true}}, false},
		{"server error, which does not tell what it did", &stepError{err: &APIError{Status: 500}}, false},
		{"network error", &stepError{err: errors.New("connection reset")}, false},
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
	err := &stepError{op: "create", label: "post", err: refusal}
	if err.Error() != "create step post: HTTP 400: already exists" || !errors.Is(err, error(refusal)) {
		t.Errorf("stepError = %q, unwrapping to %v", err, errors.Unwrap(err))
	}
}

// TestRefusedCreateAfterReads covers a create that looks identifiers up before it writes: a refusal of its first
// write changed nothing, a refusal after an accepted write may have.
func TestRefusedCreateAfterReads(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			writeJSON(w, http.StatusOK, map[string]any{"tags": []any{}})
		case r.URL.Path == "/widgets":
			writeJSON(w, http.StatusCreated, map[string]any{"id": 1})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"message": "a tag is missing"})
		}
	})
	post := "        - name: post\n          method: POST\n          path: /widgets\n          body: '{\"name\": spec.name, \"size\": spec.size}'\n"
	lookup := "        - name: lookup\n          method: GET\n          path: /tags\n"
	refused := "        - name: post\n          method: POST\n          path: /refused\n          body: '{\"name\": spec.name}'\n"
	unbuilt := "        - name: post\n          method: POST\n          path: /widgets\n          body: '{\"tag\": steps.lookup.body.tags[0]}'\n"
	tests := []struct {
		name  string
		steps string
		want  bool
	}{
		{"write refused after a read", lookup + refused, true},
		{"write that cannot be built after a read", lookup + unbuilt, true},
		{"write refused after an accepted write", post + strings.Replace(refused, "name: post", "name: extra", 1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := loadResource(t, strings.Replace(testProvider, "ENDPOINT", serverURL(t, handler), 1), replaceOnce(t, testResource, post, tt.steps))
			_, err := New(outbound.New(insecureTransport(), insecureTransport())).Create(context.Background(), newCall(r, map[string]any{"name": "w", "size": int64(1)}, ""))
			if err == nil {
				t.Fatal("Create() succeeded, want an error")
			}
			if got := Refused(err); got != tt.want {
				t.Errorf("Refused(%v) = %v, want %v", err, got, tt.want)
			}
		})
	}
}
