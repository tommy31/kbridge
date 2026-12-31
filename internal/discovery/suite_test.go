package discovery

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"testing"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/envtesting"
)

const (
	controllerNamespace = "kbridge"
	testImage           = "registry.example/kbridge:test"
	// pveToken is the Authorization header of the Proxmox API token that the suite seeds.
	pveToken = "PVEAPIToken=kbridge@pve!kbridge=pve-secret" // #nosec G101 -- fake token of the test API.
)

func TestMain(m *testing.M) {
	os.Exit(runSuite(m))
}

// runSuite runs only the unit tests when KUBEBUILDER_ASSETS is not set.
func runSuite(m *testing.M) int {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		return m.Run()
	}
	stop, err := startSuite()
	if err != nil {
		fmt.Fprintln(os.Stderr, "envtest setup:", err)
		return 1
	}
	defer stop()
	return m.Run()
}

// startSuite runs the shipped descriptors on an API server, with the discovery workloads and the seeded ProviderConfig.
func startSuite() (func(), error) {
	set, err := descriptor.Load("../../providers", nil)
	if err != nil {
		return nil, err
	}
	cfg, stopEnv, err := envtesting.Start(set)
	if err != nil {
		return nil, err
	}
	stop, err := startManager(cfg, set)
	if err != nil {
		stopEnv()
		return nil, err
	}
	return func() { stop(); stopEnv() }, nil
}

// startManager runs the discovery workloads and seeds the namespaces, Secret and ProviderConfig the tests use.
func startManager(cfg *rest.Config, set *descriptor.Set) (func(), error) {
	ctrl.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	scheme := runtime.NewScheme()
	if err := errors.Join(clientgoscheme.AddToScheme(scheme)); err != nil {
		return nil, err
	}
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Client:                 client.Options{Cache: &client.CacheOptions{Unstructured: true}},
	})
	if err != nil {
		return nil, err
	}
	err = SetupWorkloads(mgr, set, WorkloadSetup{
		Namespace: controllerNamespace,
		Options:   &WorkloadOptions{Image: testImage, ServiceAccount: "kbridge", Args: []string{"--descriptors=/providers"}},
	})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = mgr.Start(ctx)
	}()
	stop := func() { cancel(); <-done }
	if err := seed(ctx); err != nil {
		stop()
		return nil, err
	}
	return stop, nil
}

// providerConfig builds a ProviderConfig of the test namespace whose credentials are the Secret of the same name.
func providerConfig(provider string) *unstructured.Unstructured {
	pc := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"provider":          provider,
		"allowedNamespaces": []any{envtesting.Namespace},
		"credentials":       map[string]any{"source": api.SourceSecret, "secretRef": map[string]any{"name": provider}},
	}}}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	pc.SetName(provider)
	return pc
}

// selfHostedConfig builds the ProviderConfig of a provider that takes its address from it.
func selfHostedConfig(provider, endpoint string) *unstructured.Unstructured {
	pc := providerConfig(provider)
	_ = unstructured.SetNestedField(pc.Object, endpoint, "spec", "endpoint")
	return pc
}

// seed creates the namespaces, the Secrets and the ProviderConfigs that the tests use.
func seed(ctx context.Context) error {
	objs := []client.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: controllerNamespace}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: envtesting.Namespace}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "proxmox", Namespace: controllerNamespace},
			StringData: map[string]string{"value": pveToken}},
		selfHostedConfig("proxmox", "https://pve.example.internal:8006/api2/json"),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "aws", Namespace: controllerNamespace},
			StringData: map[string]string{"accessKeyId": "AKID", "secretAccessKey": "SECRET"}},
		providerConfig("aws"),
	}
	for _, o := range objs {
		if err := envtesting.Client.Create(ctx, o); err != nil {
			return err
		}
	}
	return nil
}
