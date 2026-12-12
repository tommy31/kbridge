package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"kbridge/internal/descriptor"
)

// maxResponseBytes bounds the memory one response can take.
const maxResponseBytes = 4 << 20

// APIError is an HTTP response that the step does not accept.
type APIError struct {
	Status     int
	Message    string
	Retryable  bool
	RetryAfter time.Duration
}

// Error formats the status and the provider message.
func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

// reply is a response whose body was read.
type reply struct {
	status int
	header http.Header
	body   []byte
}

// classify turns a response into a step result, errAbsent or an *APIError.
func classify(ctx context.Context, p *descriptor.Provider, s *descriptor.Step, r reply) (map[string]any, error) {
	status := r.status
	if slices.Contains(s.AbsentOn, status) {
		return nil, errAbsent
	}
	body, decodeErr := Decode(p.Spec.Encoding, r.body)
	result := map[string]any{"status": int64(status), "headers": headerMap(r.header), "body": body}
	if (status >= 200 && status < 300) || slices.Contains(s.Accept, status) {
		if decodeErr != nil {
			return nil, fmt.Errorf("decode %s response: %w", p.Spec.Encoding, decodeErr)
		}
		return result, nil
	}
	// An unreadable error body, such as a proxy HTML page, must not hide the status.
	if decodeErr != nil {
		result["body"] = nil
	}
	return nil, &APIError{
		Status:     status,
		Message:    errorMessage(ctx, p, result),
		Retryable:  slices.Contains(p.Spec.Retryable, status),
		RetryAfter: retryAfter(r.header.Get("Retry-After")),
	}
}

// errorMessage extracts a readable message from an error response with the provider expression.
func errorMessage(ctx context.Context, p *descriptor.Provider, result map[string]any) string {
	if p.Spec.ErrorMessage == nil {
		return ""
	}
	msg, err := p.Spec.ErrorMessage.EvalString(ctx, descriptor.Vars{Response: result})
	if err != nil {
		return fmt.Sprintf("errorMessage expression failed: %v", err)
	}
	return msg
}

// retryAfter parses a Retry-After header given in seconds or as an HTTP date.
func retryAfter(v string) time.Duration {
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && time.Until(t) > 0 {
		return time.Until(t)
	}
	return 0
}

// headerMap exposes response headers with lowercase names; repeated values are joined.
func headerMap(h http.Header) map[string]any {
	out := make(map[string]any, len(h))
	for k, v := range h {
		out[strings.ToLower(k)] = strings.Join(v, ", ")
	}
	return out
}

// readLimited reads a response body and fails when it exceeds maxResponseBytes.
func readLimited(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(raw) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
	}
	return raw, nil
}
