package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"k8s.io/client-go/rest"
)

func TestValidatePprofAddr(t *testing.T) {
	tests := []struct {
		name, addr string
		wantErr    bool
	}{
		{"disabled", "", false},
		{"ipv4 loopback", "127.0.0.1:6060", false},
		{"ipv6 loopback", "[::1]:6060", false},
		{"localhost", "localhost:6060", false},
		{"all interfaces", "0.0.0.0:6060", true},
		{"empty host", ":6060", true},
		{"public address", "10.0.0.5:6060", true},
		{"no port", "127.0.0.1", true},
		{"port zero", "127.0.0.1:0", true},
		{"port too large", "127.0.0.1:70000", true},
		{"port not a number", "127.0.0.1:http", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validatePprofAddr(tt.addr)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validatePprofAddr(%q) error = %v, want error %v", tt.addr, err, tt.wantErr)
			}
		})
	}
}

func TestParseRunFlagsPprof(t *testing.T) {
	o, _, err := parseRunFlags([]string{"--namespace", "kbridge"}, nil)
	if err != nil || o.pprofAddr != "" {
		t.Fatalf("default pprof address = %q, %v; want disabled", o.pprofAddr, err)
	}
	o, _, err = parseRunFlags([]string{"--namespace", "kbridge", "--pprof-addr", "127.0.0.1:6060"}, nil)
	if err != nil || o.pprofAddr != "127.0.0.1:6060" {
		t.Fatalf("pprof address = %q, %v; want 127.0.0.1:6060", o.pprofAddr, err)
	}
	if _, _, err := parseRunFlags([]string{"--namespace", "kbridge", "--pprof-addr", "0.0.0.0:6060"}, nil); err == nil {
		t.Fatal("parseRunFlags() accepted a non-loopback pprof address")
	}
}

// freeLoopbackAddr returns a loopback address with a port that nothing listens on at the time of the call.
func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return addr
}

func TestManagerServesPprofWhenAddressIsSet(t *testing.T) {
	addr := freeLoopbackAddr(t)
	o := runOptions{metricsAddr: "0", healthAddr: "0", pprofAddr: addr}
	scheme, err := newScheme()
	if err != nil {
		t.Fatalf("newScheme() error = %v", err)
	}
	mgr, err := newManager(&rest.Config{Host: "http://127.0.0.1:1"}, scheme, o)
	if err != nil {
		t.Fatalf("newManager() error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/debug/pprof/", nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /debug/pprof/ status = %d, want 200", resp.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pprof server never answered on %s: %v", addr, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("manager stopped with error %v", err)
	}
}
