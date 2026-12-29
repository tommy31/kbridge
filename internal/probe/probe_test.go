package probe

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kbridge/internal/topology"
)

func quick() *Prober {
	p := New()
	p.connectWait, p.answerWait, p.retryWait = time.Second, 200*time.Millisecond, time.Millisecond
	return p
}

// one measures a single route, which another one that works accompanies.
func one(t *testing.T, p *Prober, target topology.Target) (topology.Probe, bool) {
	t.Helper()
	works := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer works.Close()
	target.Route = "route"
	p.started = time.Time{}
	p.Measure([]topology.Target{target, {Route: "works", URL: works.URL}})
	waitRound(p) // Only the first measure is waited for.
	probe, ok := p.last["route"]
	return probe, ok
}

func TestAnswers(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	status := func(path string, code int) {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) })
	}
	status("/ok", http.StatusOK)
	status("/missing", http.StatusNotFound)
	status("/refused", http.StatusUnauthorized)
	status("/broken", http.StatusBadGateway)
	redirect := func(path, to string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) })
	}
	redirect("/to-broken", "/broken")
	redirect("/login", "http://login.example.invalid/")
	mux.HandleFunc("/slow", func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	mux.HandleFunc("/cut", func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	mux.HandleFunc("/once", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "kbridge-ui" || r.Method != http.MethodGet || len(r.Cookies()) > 0 || calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	for _, tc := range []struct {
		path        string
		behindLogin bool
		answer      string
		down, login bool
	}{
		{"/ok", false, "HTTP 200", false, false},
		{"/ok", true, "HTTP 200", false, false},
		{"/missing", false, "HTTP 404", false, false},
		{"/refused", false, "HTTP 401", false, false},
		{"/refused", true, "HTTP 401", false, true},
		{"/login", false, "HTTP 302", false, false},
		{"/login", true, "HTTP 302", false, true},
		{"/broken", true, "HTTP 502", true, false},
		{"/to-broken", true, "HTTP 302", false, false}, // A redirect is not followed.
		{"/slow", false, "no answer within 200ms", true, false},
		{"/cut", false, "connection closed without an answer", true, false},
		{"/once", false, "HTTP 200", false, false},
	} {
		got, ok := one(t, quick(), topology.Target{URL: server.URL + tc.path, Login: tc.behindLogin})
		if !ok || got.Answer != tc.answer || got.Down != tc.down || got.Login != tc.login || got.At == "" || (got.Since != "") != tc.down {
			t.Errorf("%s (login: %v) = %+v, want %q", tc.path, tc.behindLogin, got, tc.answer)
		}
	}
}

// A route whose name leads nowhere, or to a machine with another certificate, is asked through its ingress controller.
func TestControllerAddress(t *testing.T) {
	host := ""
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { host = r.Host }))
	defer server.Close()
	address := strings.TrimPrefix(server.URL, "https://")
	for name, target := range map[string]topology.Target{
		"cloud.example.invalid": {URL: "https://cloud.example.invalid/", Via: []string{"127.0.0.1:1", address}},
		address:                 {URL: server.URL, Via: []string{address}},
	} {
		p := quick()
		if got, ok := one(t, p, target); !ok || got.Down || host != name {
			t.Errorf("%s: %+v, asked %q", name, got, host)
		}
		if p.via["route"] != address {
			t.Errorf("%s: the way that worked is %q", name, p.via["route"])
		}
	}
	if got, ok := one(t, quick(), topology.Target{URL: server.URL}); ok {
		t.Errorf("a machine with another certificate = %+v, want no measure", got)
	}
}

// No connection is an outage only once the route was reached, and while the others are.
func TestLostConnection(t *testing.T) {
	broken := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if broken {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	target := topology.Target{Route: "route", URL: server.URL}
	p := quick()
	first := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	now := first
	p.now = func() time.Time { return now }
	if got, _ := one(t, p, target); got.Since != "2026-01-02T12:00:00Z" {
		t.Errorf("first failure = %+v", got)
	}
	server.Close()
	now = first.Add(time.Hour)
	if got, _ := one(t, p, target); !got.Down || got.Answer != "no connection" || got.Since != "2026-01-02T12:00:00Z" || got.At != "2026-01-02T13:00:00Z" {
		t.Errorf("a lost route = %+v", got)
	}
	p.started = time.Time{}
	p.Measure([]topology.Target{target})
	waitRound(p)
	if got, ok := p.last["route"]; ok {
		t.Errorf("without any route in reach = %+v, want no measure", got)
	}
	if _, ok := one(t, quick(), target); ok {
		t.Error("a route that was never reached is measured")
	}
}

func waitRound(p *Prober) {
	p.mu.Lock()
	round := p.round
	p.mu.Unlock()
	<-round
}

func TestRoundsAreSpaced(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer server.Close()
	p := quick()
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	p.now = func() time.Time { return now }
	targets := []topology.Target{{Route: "a", URL: server.URL}, {Route: "bad", URL: (&url.URL{Scheme: "http", Host: "a b"}).String()}}
	for range 3 {
		p.Measure(targets)
	}
	if calls.Load() != 1 {
		t.Errorf("%d requests within the interval", calls.Load())
	}
	now = now.Add(interval)
	p.Measure(targets)
	waitRound(p)
	if calls.Load() != 2 {
		t.Errorf("%d requests after the interval", calls.Load())
	}
}
