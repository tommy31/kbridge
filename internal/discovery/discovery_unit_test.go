package discovery

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/envtesting"
)

func TestResourceName(t *testing.T) {
	tests := map[string]string{
		"O4s15-RH34-K-WORKER-01": "o4s15-rh34-k-worker-01",
		"my_vm 2":                "my-vm-2",
		"-dns.name.":             "dns.name",
		"___":                    "",
		"a..b":                   "",
		strings.Repeat("a", 300): strings.Repeat("a", 253),
	}
	for in, want := range tests {
		if got := resourceName(in); got != want {
			t.Errorf("resourceName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWorkloadName(t *testing.T) {
	if got := workloadName("pve"); got != "kbridge-discover-pve" {
		t.Fatalf("workloadName(pve) = %q", got)
	}
	long := strings.Repeat("a", 80)
	a, b := workloadName(long), workloadName(long+"b")
	if len(a) != 63 || a == b {
		t.Fatalf("long names %q and %q must be 63 characters and differ", a, b)
	}
}

func TestWorkloadVersion(t *testing.T) {
	pc := discoveryConfig("pve", nil)
	d := api.DiscoverySpec{Mode: api.DiscoveryOnce, Namespace: "infra"}
	hash := func(o metav1.ObjectMeta) string { return o.Annotations[api.AnnotationDiscoveryHash] }
	old := &workloads{namespace: "kbridge", opts: &WorkloadOptions{Image: "kbridge:1"}}
	upgraded := &workloads{namespace: "kbridge", opts: &WorkloadOptions{Image: "kbridge:2"}}
	// An upgrade of kbridge must not run the Job again, and must roll the Deployment.
	if hash(old.job(pc, d, "x").ObjectMeta) != hash(upgraded.job(pc, d, "x").ObjectMeta) {
		t.Error("a new image changes the version of the Job")
	}
	if hash(old.deployment(pc, d, "x").ObjectMeta) == hash(upgraded.deployment(pc, d, "x").ObjectMeta) {
		t.Error("a new image keeps the version of the Deployment")
	}
	changed := d
	changed.Resources = []string{"virtual-machine"}
	if hash(old.job(pc, d, "x").ObjectMeta) == hash(old.job(pc, changed, "x").ObjectMeta) {
		t.Error("new settings keep the version of the Job")
	}
}

func TestWorkloadPodFollowsTheController(t *testing.T) {
	opts := &WorkloadOptions{
		Image: "kbridge:1", Env: []corev1.EnvVar{{Name: "HTTPS_PROXY", Value: "http://proxy:3128"}},
		Volumes:      []corev1.Volume{{Name: "descriptors"}},
		VolumeMounts: []corev1.VolumeMount{{Name: "descriptors", MountPath: "/providers"}},
		NodeSelector: map[string]string{"pool": "infra"}, Tolerations: []corev1.Toleration{{Key: "infra"}}, PriorityClassName: "high",
	}
	w := &workloads{namespace: "kbridge", opts: opts}
	spec := w.podTemplate(discoveryConfig("pve", nil), api.DiscoverySpec{}, false).Spec
	c := spec.Containers[0]
	if len(c.Env) != 1 || len(c.VolumeMounts) != 1 || len(spec.Volumes) != 1 || spec.NodeSelector["pool"] != "infra" ||
		len(spec.Tolerations) != 1 || spec.PriorityClassName != "high" {
		t.Fatalf("pod = %+v", spec)
	}
}

// A controller that cannot describe the discovery pod says so on the ProviderConfig that asks for a discovery.
func TestWorkloadUnavailable(t *testing.T) {
	ctx := context.Background()
	pc := discoveryConfig("pve", map[string]any{"mode": api.DiscoveryOnce, "namespace": envtesting.Namespace})
	c := fake.NewClientBuilder().WithScheme(clientgoscheme.Scheme).WithObjects(pc).WithStatusSubresource(pc).Build()
	w := &workloads{client: c, reader: c, namespace: controllerNamespace, unavailable: errors.New("POD_NAME is not set")}
	if _, err := w.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKey{Name: "pve"}}); err != nil {
		t.Fatal(err)
	}
	got := discoveryConfig("pve", nil)
	if err := c.Get(ctx, client.ObjectKey{Name: "pve"}, got); err != nil {
		t.Fatal(err)
	}
	if !envtesting.ConditionIs(got, api.ConditionDiscovered, "False", reasonDiscoveryUnavailable) {
		t.Fatalf("status = %v", got.Object["status"])
	}
}

func TestSetupWorkloadsWithoutDiscovery(t *testing.T) {
	set := &descriptor.Set{}
	if Enabled(set) {
		t.Fatal("Enabled() reports a discovery for a resource without one")
	}
	// Without a discovery section, the manager is not needed, so nil is enough to show that nothing is registered.
	if err := SetupWorkloads(nil, set, WorkloadSetup{}); err != nil {
		t.Fatalf("SetupWorkloads() = %v, want nothing registered", err)
	}
}

func TestSetDiscoveredErrors(t *testing.T) {
	ctx := context.Background()
	pc := selfHostedConfig("proxmox", "https://pve.example.internal:8006/api2/json")
	c := fake.NewClientBuilder().WithScheme(clientgoscheme.Scheme).Build()
	if err := setDiscovered(ctx, c, pc, true, reasonDiscoveryComplete, "ok"); err == nil || !strings.Contains(err.Error(), "record the discovery") {
		t.Fatalf("setDiscovered() without the object = %v, want the patch refused", err)
	}
	pc.Object["status"] = "broken"
	if err := setDiscovered(ctx, c, pc, true, reasonDiscoveryComplete, "ok"); err == nil || !strings.Contains(err.Error(), "decode status") {
		t.Fatalf("setDiscovered() with a broken status = %v, want the decode error", err)
	}
}
