// Package providertest runs ResourceTest cases with the real engine against scripted HTTP calls, without network or cluster.
package providertest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// errUnexpected is returned to the engine for a request the script did not expect.
var errUnexpected = errors.New("request not expected by the test")

// script is an http.RoundTripper that answers each request with the next scripted response; one case uses it at a time.
type script struct {
	encoding descriptor.Encoding
	calls    []descriptor.TestCall
	next     int
	problems []string
}

// RoundTrip checks req against the next expected call and returns its response.
func (s *script) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, err := readBody(req)
	if err != nil {
		return nil, err
	}
	if s.next >= len(s.calls) {
		s.problems = append(s.problems, fmt.Sprintf("unexpected request %s %s", req.Method, requestPath(req)))
		return nil, errUnexpected
	}
	call := s.calls[s.next]
	s.next++
	if diffs := s.check(call.Expect, req, raw); len(diffs) > 0 {
		s.problems = append(s.problems, fmt.Sprintf("call %d (%s %s): %s", s.next, call.Expect.Method, call.Expect.Path, strings.Join(diffs, "; ")))
	}
	return s.respond(req, call.Respond)
}

// missing reports the expected calls the operation did not make.
func (s *script) missing() []string {
	var out []string
	for i := s.next; i < len(s.calls); i++ {
		out = append(out, fmt.Sprintf("call %d (%s %s) was not made", i+1, s.calls[i].Expect.Method, s.calls[i].Expect.Path))
	}
	return out
}

// check compares a request with its expectation and returns the differences.
func (s *script) check(want descriptor.TestRequest, req *http.Request, raw []byte) []string {
	var diffs []string
	if req.Method != want.Method {
		diffs = append(diffs, fmt.Sprintf("method %s, want %s", req.Method, want.Method))
	}
	if want.Host != "" && req.URL.Host != want.Host {
		diffs = append(diffs, fmt.Sprintf("host %s, want %s", req.URL.Host, want.Host))
	}
	if got := requestPath(req); got != want.Path {
		diffs = append(diffs, fmt.Sprintf("path %s, want %s", got, want.Path))
	}
	for _, name := range slices.Sorted(maps.Keys(want.Headers)) {
		if got := req.Header.Get(name); got != want.Headers[name] {
			diffs = append(diffs, fmt.Sprintf("header %s %q, want %q", name, got, want.Headers[name]))
		}
	}
	if want.Body == nil && want.BodyContains == nil {
		return diffs
	}
	body, err := s.decode(req, raw)
	switch {
	case err != nil:
		diffs = append(diffs, fmt.Sprintf("body: %v", err))
	case want.Body != nil && !engine.Equal(want.Body, body):
		diffs = append(diffs, fmt.Sprintf("body %s, want %s", show(body), show(want.Body)))
	case want.BodyContains != nil && !contains(body, want.BodyContains):
		diffs = append(diffs, fmt.Sprintf("body %s does not contain %s", show(body), show(want.BodyContains)))
	}
	return diffs
}

// decode parses a request body: a form gives a map of its fields as texts, any other body follows the provider encoding.
func (s *script) decode(req *http.Request, raw []byte) (any, error) {
	if req.Header.Get("Content-Type") != engine.FormMediaType {
		return engine.Decode(s.encoding, raw)
	}
	form, err := url.ParseQuery(string(raw))
	if err != nil {
		return nil, err
	}
	fields := make(map[string]any, len(form))
	for name := range form {
		fields[name] = form.Get(name)
	}
	return fields, nil
}

// respond builds the scripted response.
func (s *script) respond(req *http.Request, r descriptor.TestResponse) (*http.Response, error) {
	var raw []byte
	switch b := r.Body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		var err error
		if raw, err = engine.Encode(s.encoding, b); err != nil {
			return nil, fmt.Errorf("encode the scripted response: %w", err)
		}
	}
	h := http.Header{}
	for _, name := range slices.Sorted(maps.Keys(r.Headers)) {
		h.Set(name, r.Headers[name])
	}
	return &http.Response{
		StatusCode: r.Status, Status: http.StatusText(r.Status), Header: h, Request: req,
		Body: io.NopCloser(bytes.NewReader(raw)), ContentLength: int64(len(raw)),
	}, nil
}

// readBody returns the request body, which the engine always sends from memory.
func readBody(req *http.Request) ([]byte, error) {
	if req.Body == nil {
		return nil, nil
	}
	defer func() { _ = req.Body.Close() }()
	return io.ReadAll(req.Body)
}

// requestPath returns the escaped path of a request, with its query if any.
func requestPath(req *http.Request) string {
	if req.URL.RawQuery != "" {
		return req.URL.EscapedPath() + "?" + req.URL.RawQuery
	}
	return req.URL.EscapedPath()
}

// contains reports whether got holds every key of want, recursively; lists and scalars must be equal.
func contains(got, want any) bool {
	wm, ok := want.(map[string]any)
	if !ok {
		return engine.Equal(got, want)
	}
	gm, ok := got.(map[string]any)
	if !ok {
		return false
	}
	for k, w := range wm {
		if g, ok := gm[k]; !ok || !contains(g, w) {
			return false
		}
	}
	return true
}

// show renders a value as compact JSON for a failure message.
func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
