// Package outbound sends the HTTP requests of the provider APIs: rate limits per credentials, timeouts, bounded
// response bodies, connection transports and metrics. It knows nothing about descriptors.
package outbound

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/time/rate"
)

// maxResponseBytes bounds the memory one response can take.
const maxResponseBytes = 4 << 20

// Limit bounds the request rate of one set of credentials.
type Limit struct {
	// RPS is the sustained number of requests per second.
	RPS float64
	// Burst is the number of requests that may be sent at once.
	Burst int
}

// Request is one HTTP request to send for a set of credentials.
type Request struct {
	// Build creates the request under the timeout context, so that building and sending share one deadline.
	Build func(ctx context.Context) (*http.Request, error)
	// Key identifies the credentials that share one rate limit, usually the ProviderConfig name.
	Key string
	// Provider labels the metrics of the request.
	Provider string
	// Limit bounds the rate of Key.
	Limit Limit
	// Timeout bounds the build, the send and the read of the body.
	Timeout time.Duration
	// Insecure sends through the transport that accepts any certificate.
	Insecure bool
}

// Reply is a response whose body was read.
type Reply struct {
	Status int
	Header http.Header
	Body   []byte
}

// Sender sends requests and records their metrics. It is safe for concurrent use.
type Sender struct {
	client *http.Client
	// insecure serves the requests that accept any certificate.
	insecure *http.Client
	metrics  *metrics
	mu       sync.Mutex
	// limiters holds one entry per key. The keys are ProviderConfig names, so the map grows only with the ProviderConfigs
	// the process has used, and an entry holds no credentials. It is not pruned.
	limiters map[string]*rate.Limiter
}

// New returns a sender that uses transport, and insecure for the requests that accept any certificate.
func New(transport, insecure http.RoundTripper) *Sender {
	return &Sender{
		client:   newClient(transport),
		insecure: newClient(insecure),
		metrics:  newMetrics(),
		limiters: map[string]*rate.Limiter{},
	}
}

// Collectors returns the Prometheus collectors of the sender, for the caller to register.
func (s *Sender) Collectors() []prometheus.Collector {
	return s.metrics.collectors()
}

// Send waits for the rate limit of r.Key, then builds and sends the request under r.Timeout and returns the body.
// A build error is returned as it is, and a transport failure is recorded with the code "error".
func (s *Sender) Send(ctx context.Context, r Request) (Reply, error) {
	waitStart := time.Now()
	err := s.limiter(r.Key, r.Limit).Wait(ctx)
	s.metrics.observeWait(r.Provider, time.Since(waitStart))
	if err != nil {
		return Reply{}, fmt.Errorf("rate limit: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, r.Timeout)
	defer cancel()
	req, err := r.Build(ctx)
	if err != nil {
		return Reply{}, err
	}
	client := s.client
	if r.Insecure {
		client = s.insecure
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		s.metrics.observe(r.Provider, req.Method, "error", time.Since(start))
		return Reply{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := readLimited(resp.Body)
	s.metrics.observe(r.Provider, req.Method, strconv.Itoa(resp.StatusCode), time.Since(start))
	logr.FromContextOrDiscard(ctx).V(1).Info("api call", "provider", r.Provider,
		"method", req.Method, "host", req.URL.Host, "path", req.URL.Path, "status", resp.StatusCode)
	if err != nil {
		return Reply{}, err
	}
	return Reply{Status: resp.StatusCode, Header: resp.Header, Body: raw}, nil
}

// limiter returns the rate limiter shared by one set of credentials, rebuilt when the limit changes.
func (s *Sender) limiter(key string, want Limit) *rate.Limiter {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.limiters[key]
	if !ok || l.Limit() != rate.Limit(want.RPS) || l.Burst() != want.Burst {
		l = rate.NewLimiter(rate.Limit(want.RPS), want.Burst)
		s.limiters[key] = l
	}
	return l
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

// newClient never follows redirects, which would bypass the allowed host check and break signatures.
func newClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// DefaultTransport returns an HTTP transport that requires TLS 1.2 or later.
func DefaultTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return t
}

// InsecureTransport returns an HTTP transport that accepts any certificate, for self-hosted APIs with a self-signed one.
func InsecureTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true} // #nosec G402 -- opt-in of a ProviderConfig.
	return t
}
