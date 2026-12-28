package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"kbridge/internal/controller"
	"kbridge/internal/descriptor"
	"kbridge/internal/gen"
)

const providers = "../../providers"

func TestRun(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		code           int
		stdout, stderr string
	}{
		{"no command", nil, 2, "", "usage:"},
		{"unknown command", []string{"nope"}, 2, "", `unknown command "nope"`},
		{"help", []string{"validate", "-h"}, 0, "", "-descriptors"},
		{"missing directory flag", []string{"validate"}, 1, "", "--descriptors is required"},
		{"unknown flag", []string{"validate", "--nope"}, 1, "", "flag provided but not defined"},
		{"positional argument", []string{"validate", "--descriptors", providers, "--resources", "aws/s3-bucket", "cloudflare/r2-bucket"}, 1, "", "separate list items with commas"},
		{"all resources", []string{"validate", "--descriptors", providers}, 0, "14 resource(s) valid", ""},
		{"selected resource", []string{"validate", "--descriptors", providers, "--resources", " cloudflare/r2-bucket , "}, 0, "1 resource(s) valid", ""},
		{"load error", []string{"validate", "--descriptors", providers, "--resources", "aws/nope"}, 1, "", `"aws/nope" not found`},
		{"gen", []string{"gen", "--descriptors", providers, "--namespace", "infra"}, 0, "namespace: infra", ""},
		{"gen for the interface", []string{"gen", "--ui", "--descriptors", providers, "--service-account", "kbridge-ui"}, 0, "name: kbridge-ui", ""},
		{"gen load error", []string{"gen"}, 1, "", "--descriptors is required"},
		{"gen flag error", []string{"gen", "--nope"}, 1, "", "flag provided but not defined"},
		{"gen invalid options", []string{"gen", "--descriptors", providers, "--service-account", ""}, 1, "", "service account are required"},
		{"run", []string{"run", "--descriptors", providers}, 1, "", "--namespace is required"},
		{"test", []string{"test", "--descriptors", providers}, 0, "0 failed", ""},
		{"test selection", []string{"test", "--descriptors", providers, "--run", "^nothing$"}, 0, "0 case(s) passed, 0 failed", ""},
		{"test bad pattern", []string{"test", "--descriptors", providers, "--run", "("}, 1, "", "--run: error parsing regexp"},
		{"test load error", []string{"test"}, 1, "", "--descriptors is required"},
		{"test flag error", []string{"test", "--nope"}, 1, "", "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)
			if code != tt.code || !strings.Contains(stdout.String(), tt.stdout) || !strings.Contains(stderr.String(), tt.stderr) {
				t.Fatalf("run(%v) = %d\nstdout: %s\nstderr: %s", tt.args, code, stdout.String(), stderr.String())
			}
		})
	}
}

// syncBuffer is a bytes.Buffer safe for the concurrent writes of the controller loggers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p under the lock.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns the content written so far.
func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestTestCommandFailure(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"provider.yaml", "widget.yaml"} {
		raw, err := os.ReadFile(filepath.Join("../../internal/providertest/testdata/widgets", name)) // #nosec G304 -- fixed fixture names.
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil { // #nosec G703 -- fixed names in a test directory.
			t.Fatal(err)
		}
	}
	failing := `apiVersion: kbridge.io/v1alpha1
kind: ResourceTest
metadata:
  name: widget
spec:
  resource: widgets/widget
  cases:
    - name: read the wrong widget
      operation: read
      spec: {name: a, size: 1}
      id: w1
      calls:
        - expect: {method: GET, path: /widgets/w2}
          respond: {status: 200, body: {name: a, size: 1}}
      want: {observed: {name: a, size: 1}}
`
	if err := os.WriteFile(filepath.Join(dir, "widget-test.yaml"), []byte(failing), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"test", "--descriptors", dir}, &stdout, &stderr)
	out := stdout.String()
	if code != 1 || !strings.Contains(out, "FAIL  widgets/widget: read the wrong widget") ||
		!strings.Contains(out, "path /widgets/w1, want /widgets/w2") || !strings.Contains(out, "0 case(s) passed, 1 failed") {
		t.Fatalf("run() = %d\nstdout: %s\nstderr: %s", code, out, stderr.String())
	}
}

func TestLevelName(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug, ReplaceAttr: levelName}))
	// logr V(1) becomes slog level -1, which slog writes DEBUG+3 by default.
	logger.Log(context.Background(), slog.Level(-1), "verbose")
	logger.Debug("debug")
	logger.Info("info")
	logger.Error("error", "level", "user value")
	got := out.String()
	for _, want := range []string{
		`"level":"DEBUG","msg":"verbose"`,
		`"level":"DEBUG","msg":"debug"`,
		`"level":"INFO","msg":"info"`,
		`"level":"ERROR","msg":"error","level":"user value"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log output lacks %s:\n%s", want, got)
		}
	}
}

func TestServeErrors(t *testing.T) {
	// An empty service host makes the in-cluster configuration fail, so that no test reaches a real cluster.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	base := []string{"--descriptors", providers, "--namespace", "kbridge"}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"flag error", []string{"--nope"}, "flag provided but not defined"},
		{"missing namespace", []string{"--descriptors", providers}, "--namespace is required"},
		{"no workers", append([]string{"--workers", "0"}, base...), "--workers must be at least 1"},
		{"bad log level", append([]string{"--log-level", "loud"}, base...), "log-level"},
		{"load error", []string{"--namespace", "kbridge"}, "--descriptors is required"},
		{"no cluster", base, "unable to load in-cluster configuration"},
		{"missing kubeconfig", append([]string{"--kubeconfig", filepath.Join(t.TempDir(), "nope")}, base...), "kubernetes client configuration"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr syncBuffer
			err := serve(context.Background(), tt.args, &stderr)
			if err == nil || !strings.Contains(err.Error()+stderr.String(), tt.want) {
				t.Fatalf("serve() error = %v\nstderr: %s", err, stderr.String())
			}
		})
	}
}

// startEnv starts envtest with the ProviderConfig and S3 bucket CRDs only, and returns a client and a kubeconfig file.
func startEnv(t *testing.T) (client.Client, string) {
	t.Helper()
	set, err := descriptor.Load(providers, []string{"aws/s3-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	objs, err := gen.Manifests(set, gen.Options{Namespace: "kbridge", ServiceAccount: "kbridge"})
	if err != nil {
		t.Fatal(err)
	}
	env := &envtest.Environment{}
	for _, o := range objs {
		if c, ok := o.(*apiextv1.CustomResourceDefinition); ok {
			env.CRDs = append(env.CRDs, c)
		}
	}
	cfg, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.Stop() })
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kbridge"}}); err != nil {
		t.Fatal(err)
	}
	kc := clientcmdapi.NewConfig()
	kc.Clusters["envtest"] = &clientcmdapi.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	kc.AuthInfos["envtest"] = &clientcmdapi.AuthInfo{ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData, Token: cfg.BearerToken}
	kc.Contexts["envtest"] = &clientcmdapi.Context{Cluster: "envtest", AuthInfo: "envtest"}
	kc.CurrentContext = "envtest"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*kc, path); err != nil {
		t.Fatal(err)
	}
	return c, path
}

// freeAddr returns a local address that was free a moment ago.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

// waitUntil polls cond for up to 30 seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestServe(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS is not set; make test sets it to run the envtest integration tests")
	}
	c, kubeconfig := startEnv(t)
	health := freeAddr(t)
	args := []string{"--descriptors", providers, "--namespace", "kbridge", "--kubeconfig", kubeconfig, "--metrics-addr", "0", "--health-addr", health}

	var stderr syncBuffer
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(stderr.String())
		}
	})
	if err := serve(context.Background(), args, &stderr); err == nil || !strings.Contains(err.Error(), "buckets.r2.cloudflare.kbridge.io") {
		t.Fatalf("serve() with a missing CRD error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, append(args, "--resources", "aws/s3-bucket"), &stderr) }()
	waitUntil(t, "readiness", func() bool {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+health+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := (&http.Client{Timeout: time.Second}).Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	waitUntil(t, "leader election", func() bool {
		var lease coordinationv1.Lease
		return c.Get(ctx, client.ObjectKey{Namespace: "kbridge", Name: "kbridge"}, &lease) == nil
	})
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("serve() = %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve() did not stop after cancellation")
	}
	if !strings.Contains(stderr.String(), `"msg":"starting controllers","resources":1`) {
		t.Fatalf("missing startup log in:\n%s", stderr.String())
	}
}

func TestDiscoverErrors(t *testing.T) {
	// An empty service host makes the in-cluster configuration fail, so that no test reaches a real cluster.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	base := []string{"--descriptors", providers, "--namespace", "kbridge", "--provider-config", "pve"}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"flag error", []string{"--nope"}, "flag provided but not defined"},
		{"missing namespace", []string{"--descriptors", providers, "--provider-config", "pve"}, "--namespace is required"},
		{"missing ProviderConfig", []string{"--descriptors", providers, "--namespace", "kbridge"}, "--provider-config is required"},
		{"watch without apply", append([]string{"--watch"}, base...), "--apply"},
		{"load error", []string{"--namespace", "kbridge", "--provider-config", "pve"}, "--descriptors is required"},
		{"no cluster", base, "unable to load in-cluster configuration"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr syncBuffer
			err := discover(context.Background(), tt.args, io.Discard, &stderr)
			if err == nil || !strings.Contains(err.Error()+stderr.String(), tt.want) {
				t.Fatalf("discover() error = %v\nstderr: %s", err, stderr.String())
			}
		})
	}
}

func TestReport(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{"kind": "VirtualMachine", "metadata": map[string]any{"name": "web"}}}
	tests := []struct {
		name  string
		apply bool
		errs  []error
		out   string
	}{
		{"dry run prints the resources", false, nil, "name: web"},
		{"apply prints nothing", true, nil, ""},
		{"a failure still prints the others", false, []error{errors.New("object 7: refused")}, "name: web"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			o := discoverOptions{DiscoverOptions: controller.DiscoverOptions{ProviderConfig: "pve", Apply: tt.apply}}
			res := controller.DiscoveryResult{Objects: []*unstructured.Unstructured{obj}, Managed: 2, Errors: tt.errs}
			err := report(context.Background(), setupLogging(&stderr, slog.LevelInfo), &stdout, o, res)
			if errors.Is(err, errDiscoveryIncomplete) != (len(tt.errs) > 0) {
				t.Errorf("report() error = %v", err)
			}
			if !strings.Contains(stdout.String(), tt.out) || (tt.out == "" && stdout.Len() > 0) {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.out)
			}
			for _, e := range tt.errs {
				if !strings.Contains(stderr.String(), e.Error()) {
					t.Errorf("stderr lacks %q:\n%s", e, stderr.String())
				}
			}
			if !strings.Contains(stderr.String(), `"new":1,"alreadyManaged":2,"followed":0,"excluded":0`) {
				t.Errorf("stderr lacks the summary:\n%s", stderr.String())
			}
		})
	}
}

func TestDiscoverInCluster(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS is not set; make test sets it to run the envtest integration tests")
	}
	c, kubeconfig := startEnv(t)
	args := []string{"--descriptors", providers, "--resources", "aws/s3-bucket", "--namespace", "kbridge", "--provider-config", "nope", "--kubeconfig", kubeconfig, "--apply"}
	var stderr syncBuffer
	if err := discover(context.Background(), args, io.Discard, &stderr); err == nil || !strings.Contains(err.Error(), `ProviderConfig "nope"`) {
		t.Fatalf("discover() error = %v, want the missing ProviderConfig", err)
	}

	// A failed pass does not stop the watch: the ProviderConfig may come back.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- discover(ctx, append(args, "--watch"), io.Discard, &stderr) }()
	waitUntil(t, "a failed pass", func() bool { return strings.Contains(stderr.String(), "discovery pass failed") })
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("discover() = %v after cancellation", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("discover() did not stop after cancellation")
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "kbridge-0", Namespace: "kbridge"},
		Spec: corev1.PodSpec{
			ServiceAccountName: "kbridge", ImagePullSecrets: []corev1.LocalObjectReference{{Name: "registry"}},
			NodeSelector: map[string]string{"pool": "infra"},
			Volumes: []corev1.Volume{
				{Name: "descriptors", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
				{Name: "proxy-config", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
				{Name: "kube-api-access-abcde", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
			},
			Containers: []corev1.Container{
				{Name: "sidecar", Image: "proxy:1", VolumeMounts: []corev1.VolumeMount{{Name: "proxy-config", MountPath: "/etc/proxy"}}},
				{Name: "kbridge", Image: "kbridge:1", Env: []corev1.EnvVar{{Name: "HTTPS_PROXY", Value: "http://proxy:3128"}},
					VolumeMounts: []corev1.VolumeMount{
						{Name: "descriptors", MountPath: "/providers"},
						{Name: "kube-api-access-abcde", MountPath: "/var/run/secrets/kubernetes.io/serviceaccount"},
					}},
			},
		},
	}
	if err := c.Create(context.Background(), pod); err != nil {
		t.Fatal(err)
	}
	w, err := ownWorkload(context.Background(), c, "kbridge", "kbridge-0", []string{"--descriptors=/providers"})
	if err != nil {
		t.Fatal(err)
	}
	if w.Image != "kbridge:1" || w.ServiceAccount != "kbridge" || len(w.ImagePullSecrets) != 1 || len(w.Args) != 1 {
		t.Errorf("ownWorkload() = %+v", w)
	}
	// Discovery gets the descriptors and the proxy of the controller, neither the volume of a sidecar nor the token of this pod.
	if len(w.Volumes) != 1 || w.Volumes[0].Name != "descriptors" || len(w.VolumeMounts) != 1 || len(w.Env) != 1 || w.NodeSelector["pool"] != "infra" {
		t.Errorf("ownWorkload() copied volumes %+v, mounts %+v, env %+v", w.Volumes, w.VolumeMounts, w.Env)
	}
	for _, name := range []string{"", "gone"} {
		if _, err := ownWorkload(context.Background(), c, "kbridge", name, nil); err == nil {
			t.Errorf("ownWorkload(%q) succeeded", name)
		}
	}
}

func TestDeployManifestsUpToDate(t *testing.T) {
	// The kustomize manifests and the Helm chart ship the same generated file.
	for file, flags := range map[string][]string{
		"deploy/generated.yaml":               nil,
		"charts/kbridge/files/generated.yaml": nil,
		"deploy/ui/rbac.yaml":                 {"--ui", "--service-account", "kbridge-ui"},
	} {
		want, err := fs.ReadFile(os.DirFS("../.."), file)
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if code := run(append([]string{"gen", "--descriptors", providers}, flags...), &got, io.Discard); code != 0 {
			t.Fatalf("gen exited with %d", code)
		}
		if got.String() != string(want) {
			t.Errorf("%s is stale: run make manifests", file)
		}
	}
}
