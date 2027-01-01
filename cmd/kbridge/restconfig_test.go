package main

import (
	"path/filepath"
	"testing"

	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// TestRestConfigHasNoClientSideLimit guards the pacing of Kubernetes requests: a configuration left at its zero
// value gets the client-go default of 5 requests per second, which caps the reconciliations of each kind.
func TestRestConfigHasNoClientSideLimit(t *testing.T) {
	kc := clientcmdapi.NewConfig()
	kc.Clusters["test"] = &clientcmdapi.Cluster{Server: "https://127.0.0.1:6443"}
	kc.AuthInfos["test"] = &clientcmdapi.AuthInfo{Token: "test"}
	kc.Contexts["test"] = &clientcmdapi.Context{Cluster: "test", AuthInfo: "test"}
	kc.CurrentContext = "test"
	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*kc, path); err != nil {
		t.Fatal(err)
	}

	cfg, err := restConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.QPS != -1 {
		t.Errorf("QPS = %v, want -1, which turns the client-side rate limit off", cfg.QPS)
	}
}

// TestRestConfigFailsWithoutKubeconfigOutsideACluster checks that a missing configuration is an error, not a default.
func TestRestConfigFailsWithoutKubeconfigOutsideACluster(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	if _, err := restConfig(""); err == nil {
		t.Fatal("restConfig without a kubeconfig outside a cluster returned no error")
	}
}
