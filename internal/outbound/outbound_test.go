package outbound

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// errBuild is the failure of a request builder in these tests.
var errBuild = errors.New("build failed")

// getBuilder returns a builder of a GET request to url under the context it receives.
func getBuilder(url string) func(context.Context) (*http.Request, error) {
	return func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	}
}

// request returns a request to url with a generous timeout and its own limiter key.
func request(url string) Request {
	return Request{
		Build: getBuilder(url), Key: "pc", Provider: "acme", Limit: Limit{RPS: 1000, Burst: 1000}, Timeout: 5 * time.Second,
	}
}

// serve starts an HTTP test server that answers with handler and closes with the test.
func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv.URL
}

// countingTransport counts the requests it receives and fails them.
type countingTransport struct{ calls int }

// RoundTrip counts the request.
func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.calls++
	return nil, errors.New("no network in this test")
}

func TestSendReturnsBodyAndRecordsMetrics(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Test", "yes")
		_, _ = io.WriteString(w, "ok")
	})
	s := New(http.DefaultTransport, http.DefaultTransport)
	reply, err := s.Send(context.Background(), request(url))
	if err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if reply.Status != http.StatusOK || string(reply.Body) != "ok" || reply.Header.Get("X-Test") != "yes" {
		t.Fatalf("Send() = %+v", reply)
	}
	if got := testutil.ToFloat64(s.metrics.requests.WithLabelValues("acme", http.MethodGet, "200")); got != 1 {
		t.Fatalf("200 counter = %v", got)
	}
}

func TestSendRecordsTransportFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	s := New(http.DefaultTransport, http.DefaultTransport)
	if _, err := s.Send(context.Background(), request(url)); err == nil {
		t.Fatal("Send() to a closed port succeeded")
	}
	if got := testutil.ToFloat64(s.metrics.requests.WithLabelValues("acme", http.MethodGet, "error")); got != 1 {
		t.Fatalf("error counter = %v", got)
	}
	if n := testutil.CollectAndCount(s.metrics.duration); n != 1 {
		t.Fatalf("duration series = %d, want 1", n)
	}
}

func TestSendReturnsBuildErrorAsIs(t *testing.T) {
	s := New(http.DefaultTransport, http.DefaultTransport)
	r := request("")
	r.Build = func(context.Context) (*http.Request, error) { return nil, errBuild }
	if _, err := s.Send(context.Background(), r); !errors.Is(err, errBuild) {
		t.Fatalf("Send() error = %v, want the build error unchanged", err)
	}
	if n := testutil.CollectAndCount(s.metrics.requests); n != 0 {
		t.Fatalf("a request that was not sent was counted: %d series", n)
	}
}

func TestSendWaitsForRateLimitUnderCallerContext(t *testing.T) {
	s := New(http.DefaultTransport, http.DefaultTransport)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := s.Send(ctx, request("http://127.0.0.1:1"))
	if err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("Send() with a cancelled context error = %v, want a rate limit error", err)
	}
}

func TestSendTimeoutBoundsTheRequest(t *testing.T) {
	url := serve(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	r := request(url)
	r.Timeout = 50 * time.Millisecond
	_, err := New(http.DefaultTransport, http.DefaultTransport).Send(context.Background(), r)
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Fatalf("Send() error = %v, want a deadline error", err)
	}
}

func TestSendTimeoutCoversTheBuild(t *testing.T) {
	r := request("")
	r.Timeout = time.Nanosecond
	r.Build = func(ctx context.Context) (*http.Request, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if _, err := New(http.DefaultTransport, http.DefaultTransport).Send(context.Background(), r); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send() error = %v, want the deadline of the build", err)
	}
}

func TestSendRejectsOversizedBody(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat(" ", maxResponseBytes+1)))
	})
	_, err := New(http.DefaultTransport, http.DefaultTransport).Send(context.Background(), request(url))
	if err == nil || !strings.Contains(err.Error(), "response exceeds") {
		t.Fatalf("Send() error = %v, want the size error", err)
	}
}

func TestReadLimited(t *testing.T) {
	if raw, err := readLimited(strings.NewReader("abc")); err != nil || string(raw) != "abc" {
		t.Fatalf("readLimited() = %q, %v", raw, err)
	}
	if _, err := readLimited(failingReader{}); err == nil || !strings.Contains(err.Error(), "read response") {
		t.Fatalf("readLimited() error = %v, want a read error", err)
	}
}

// failingReader fails every read.
type failingReader struct{}

// Read always fails.
func (failingReader) Read([]byte) (int, error) { return 0, errBuild }

func TestSendRoutesInsecureRequests(t *testing.T) {
	verified, insecure := &countingTransport{}, &countingTransport{}
	s := New(verified, insecure)
	r := request("https://api.acme.test")
	_, _ = s.Send(context.Background(), r)
	r.Insecure = true
	_, _ = s.Send(context.Background(), r)
	_, _ = s.Send(context.Background(), r)
	if verified.calls != 1 || insecure.calls != 2 {
		t.Fatalf("verified transport got %d calls and insecure %d, want 1 and 2", verified.calls, insecure.calls)
	}
}

func TestSendDoesNotFollowRedirects(t *testing.T) {
	target := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "moved") })
	url := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusFound)
	})
	reply, err := New(http.DefaultTransport, http.DefaultTransport).Send(context.Background(), request(url))
	if err != nil || reply.Status != http.StatusFound {
		t.Fatalf("Send() = %+v, %v; want the redirect itself", reply, err)
	}
}

func TestLimiter(t *testing.T) {
	s := New(http.DefaultTransport, http.DefaultTransport)
	a := s.limiter("k", Limit{RPS: 1, Burst: 1})
	if s.limiter("k", Limit{RPS: 1, Burst: 1}) != a {
		t.Fatal("limiter was not reused")
	}
	if s.limiter("k", Limit{RPS: 2, Burst: 1}) == a {
		t.Fatal("limiter was not rebuilt after a limit change")
	}
	if s.limiter("other", Limit{RPS: 1, Burst: 1}) == s.limiter("k", Limit{RPS: 1, Burst: 1}) {
		t.Fatal("two keys share one limiter")
	}
}

func TestTransports(t *testing.T) {
	tr, ok := DefaultTransport().(*http.Transport)
	if !ok || tr.TLSClientConfig.MinVersion != tls.VersionTLS12 || tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("DefaultTransport() does not verify certificates with TLS 1.2")
	}
	insecure, ok := InsecureTransport().(*http.Transport)
	if !ok || !insecure.TLSClientConfig.InsecureSkipVerify || insecure.TLSClientConfig.MinVersion != tls.VersionTLS12 {
		t.Fatal("InsecureTransport() verifies certificates")
	}
}

func TestCollectors(t *testing.T) {
	if n := len(New(http.DefaultTransport, http.DefaultTransport).Collectors()); n != 3 {
		t.Fatalf("Collectors() returned %d collectors, want 3", n)
	}
}

// waitSamples returns the number of observations of the rate limit wait histogram for provider, as gathered by a registry.
func waitSamples(t *testing.T, s *Sender, provider string) uint64 {
	t.Helper()
	reg := prometheus.NewRegistry()
	reg.MustRegister(s.Collectors()...)
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather() error = %v", err)
	}
	for _, f := range families {
		if f.GetName() != "kbridge_api_rate_limit_wait_seconds" {
			continue
		}
		for _, m := range f.GetMetric() {
			if len(m.GetLabel()) == 1 && m.GetLabel()[0].GetValue() == provider {
				return m.GetHistogram().GetSampleCount()
			}
		}
	}
	return 0
}

func TestRateLimitWaitIsRecordedPerProvider(t *testing.T) {
	url := serve(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	s := New(http.DefaultTransport, http.DefaultTransport)
	r := request(url)
	r.Limit = Limit{RPS: 100, Burst: 1}
	for range 2 {
		if _, err := s.Send(context.Background(), r); err != nil {
			t.Fatalf("Send() error = %v", err)
		}
	}
	if n := waitSamples(t, s, "acme"); n != 2 {
		t.Fatalf("wait samples for acme = %d, want 2 (one per Send)", n)
	}
	if n := waitSamples(t, s, "other"); n != 0 {
		t.Fatalf("wait samples for another provider = %d, want 0", n)
	}
}

func TestRateLimitWaitIsRecordedOnCancellation(t *testing.T) {
	s := New(http.DefaultTransport, http.DefaultTransport)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Send(ctx, request("http://127.0.0.1:1")); err == nil {
		t.Fatal("Send() with a cancelled context succeeded")
	}
	if n := waitSamples(t, s, "acme"); n != 1 {
		t.Fatalf("wait samples after a cancelled wait = %d, want 1", n)
	}
}
