package outbound

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// benchLimit never makes a request wait, so that the benchmarks measure the sending path.
var benchLimit = Limit{RPS: 1e9, Burst: 1 << 20}

// benchServer starts a server that answers every request with a body of size bytes and closes with the benchmark.
func benchServer(b *testing.B, size int) string {
	b.Helper()
	body := strings.Repeat("x", size)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	b.Cleanup(srv.Close)
	return srv.URL
}

// benchRequest returns a GET request to url under the benchmark limit.
func benchRequest(url, key string) Request {
	return Request{
		Build: getBuilder(url), Key: key, Provider: "bench", Limit: benchLimit, Timeout: 10 * time.Second,
	}
}

// BenchmarkSendSmall measures one serial Send of a small response body.
func BenchmarkSendSmall(b *testing.B) {
	s := New(DefaultTransport(), InsecureTransport())
	r := benchRequest(benchServer(b, 64), "pc")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := s.Send(context.Background(), r); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkSendSmallParallel measures Send of a small response body from GOMAXPROCS goroutines.
func BenchmarkSendSmallParallel(b *testing.B) {
	s := New(DefaultTransport(), InsecureTransport())
	r := benchRequest(benchServer(b, 64), "pc")
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := s.Send(context.Background(), r); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

// BenchmarkSendLarge measures one serial Send of a response body of about 1 MiB.
func BenchmarkSendLarge(b *testing.B) {
	s := New(DefaultTransport(), InsecureTransport())
	r := benchRequest(benchServer(b, 1<<20), "pc")
	b.SetBytes(1 << 20)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := s.Send(context.Background(), r); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkLimiterLookup measures the lookup of the rate limiter of one key among 10 000 keys.
func BenchmarkLimiterLookup(b *testing.B) {
	const keys = 10_000
	s := New(DefaultTransport(), InsecureTransport())
	names := make([]string, keys)
	for i := range names {
		names[i] = fmt.Sprintf("providerconfig-%d", i)
		s.limiter(names[i], benchLimit)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		s.limiter(names[i%keys], benchLimit)
	}
}
