package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// kubeconfigFor writes a kubeconfig that names the given API server.
func kubeconfigFor(t *testing.T, server string) string {
	t.Helper()
	cfg := clientcmdapi.NewConfig()
	cfg.Clusters["test"] = &clientcmdapi.Cluster{Server: server}
	cfg.Contexts["test"] = &clientcmdapi.Context{Cluster: "test"}
	cfg.CurrentContext = "test"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*cfg, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// request sends a GET for the given Host and returns the status and the body.
func request(t *testing.T, url, host string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func TestServeUI(t *testing.T) {
	api := httptest.NewServer(http.NotFoundHandler())
	defer api.Close()
	kubeconfig := kubeconfigFor(t, api.URL)
	for _, tc := range []struct {
		addr    string
		foreign int
		warning string
		flags   []string
	}{
		{"127.0.0.1:0", http.StatusForbidden, "", nil},
		{":0", http.StatusOK, "reads every managed resource\n", nil},
		{":0", http.StatusOK, "state of the workloads\n", []string{"--map", "--probe"}},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		var stdout, stderr syncBuffer
		done := make(chan error, 1)
		go func() {
			done <- serveUI(ctx, append([]string{"--kubeconfig", kubeconfig, "--addr", tc.addr}, tc.flags...), &stdout, &stderr)
		}()
		port := ""
		for deadline := time.Now().Add(10 * time.Second); port == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if m := regexp.MustCompile(`http://.*:(\d+)\n`).FindStringSubmatch(stdout.String()); m != nil {
				port = m[1]
			}
		}
		if port == "" {
			t.Fatalf("%s: no address printed; stderr: %s", tc.addr, stderr.String())
		}
		if code, body := request(t, "http://127.0.0.1:"+port+"/", ""); code != http.StatusOK || !strings.Contains(body, "<title>kbridge</title>") {
			t.Errorf("%s: page = %d", tc.addr, code)
		}
		if code, body := request(t, "http://127.0.0.1:"+port+"/api/overview", ""); code != http.StatusBadGateway || !strings.Contains(body, "error") {
			t.Errorf("%s: overview of a cluster without API = %d %s", tc.addr, code, body)
		}
		if code, _ := request(t, "http://127.0.0.1:"+port+"/healthz", "kbridge.example"); code != tc.foreign {
			t.Errorf("%s: foreign host = %d, want %d", tc.addr, code, tc.foreign)
		}
		if got := stderr.String(); (got == "") != (tc.warning == "") || !strings.HasSuffix(got, tc.warning) {
			t.Errorf("%s: warning = %q, want %q", tc.addr, got, tc.warning)
		}
		cancel()
		if err := <-done; err != nil {
			t.Errorf("%s: serveUI() = %v after a stop", tc.addr, err)
		}
	}
}

func TestServeUIErrors(t *testing.T) {
	kubeconfig := kubeconfigFor(t, "http://127.0.0.1:1")
	var lc net.ListenConfig
	busy, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()
	for name, args := range map[string][]string{
		"flag provided but not defined":   {"--nope"},
		"--probe needs --map":             {"--probe"},
		"kubernetes client configuration": {"--kubeconfig", filepath.Join(t.TempDir(), "absent")},
		"address already in use":          {"--kubeconfig", kubeconfig, "--addr", busy.Addr().String()},
	} {
		if err := serveUI(context.Background(), args, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("serveUI(%v) = %v, want %q", args, err, name)
		}
	}
	// A server whose listener is closed stops with the error instead of waiting for the end of ctx.
	_ = busy.Close()
	if err := serveUntil(context.Background(), &http.Server{ReadHeaderTimeout: time.Second}, busy); !errors.Is(err, net.ErrClosed) {
		t.Errorf("serveUntil() on a closed listener = %v", err)
	}
}

// The optional manifests name the flags and the port that the command really has.
func TestUIDeployment(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/ui/ui.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"- ui\n", "--addr=:8090", "containerPort: 8090", "serviceAccountName: kbridge-ui"} {
		if !bytes.Contains(raw, []byte(needle)) {
			t.Errorf("deploy/ui/ui.yaml misses %q", needle)
		}
	}
}
