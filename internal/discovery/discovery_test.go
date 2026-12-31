package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
	"kbridge/internal/envtesting"
)

var vmGVK = schema.GroupVersionKind{Group: "compute.proxmox.kbridge.io", Version: "v1alpha1", Kind: "VirtualMachine"}

// guestAPI serves the Proxmox VE calls that the discovery of guests makes.
type guestAPI struct {
	mu     sync.Mutex
	guests map[string]map[string]any
	// reads counts the calls that read one guest, which a pass must spare for the guests it does not take over.
	reads int
}

// ServeHTTP answers the listing, the configuration and the status of the guests.
func (g *guestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	reply := func(data any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}
	if r.Header.Get("Authorization") != pveToken {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api2/json")
	if path == "/cluster/resources" {
		list := []any{map[string]any{"type": "qemu", "vmid": 9000, "node": "pve1", "template": 1}}
		for id := range g.guests {
			list = append(list, map[string]any{"type": "qemu", "vmid": json.Number(id), "node": "pve1", "status": "running"})
		}
		reply(list)
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 5 || g.guests[parts[3]] == nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if parts[4] == "config" {
		g.reads++
		reply(g.guests[parts[3]])
		return
	}
	reply(map[string]any{"status": "running"})
}

// add stores a guest with a boot disk and a network device.
func (g *guestAPI) add(id, name string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.guests[id] = map[string]any{
		"name": name, "cores": 2, "memory": "2048", "cpu": "host",
		"scsi0": "local-lvm:vm-" + id + "-disk-0,size=20G", "net0": "virtio=BC:24:11:00:00:01,bridge=vmbr0",
		"agent": "1", "onboot": 1,
	}
}

// newDiscoverer returns a discoverer of the proxmox ProviderConfig that sends to api.
func newDiscoverer(t *testing.T, api http.Handler, opts DiscoverOptions) *Discoverer {
	t.Helper()
	set, err := descriptor.Load("../../providers", []string{"proxmox/virtual-machine"})
	if err != nil {
		t.Fatal(err)
	}
	transport := handlerTransport{api}
	if opts.ProviderConfig == "" {
		opts.ProviderConfig = "proxmox"
	}
	opts.Namespace, opts.Transport, opts.InsecureTransport = controllerNamespace, transport, transport
	d, err := NewDiscoverer(envtesting.Client, set, opts)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// handlerTransport answers requests with a handler, without a network.
type handlerTransport struct{ h http.Handler }

// RoundTrip serves req with the handler.
func (h handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	h.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

// vmObject returns an empty VirtualMachine of the test namespace, for fetch.
func vmObject(name string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(vmGVK)
	obj.SetNamespace(envtesting.Namespace)
	obj.SetName(name)
	return obj
}

// existingVM creates a managed guest that the reconciler leaves alone: it orphans and ignores drift.
func existingVM(t *testing.T, name, id string) *unstructured.Unstructured {
	t.Helper()
	obj := envtesting.ManagedObject(vmGVK, name, "proxmox", map[string]any{
		"vmid": int64(100), "node": "pve1", "storage": "local-lvm", "diskSize": int64(20), "bridge": "vmbr0",
	}, map[string]any{"driftPolicy": "Ignore", "deletionPolicy": "Orphan"})
	obj.SetAnnotations(map[string]string{api.AnnotationExternalName: id})
	envtesting.Create(t, obj)
	t.Cleanup(func() { envtesting.DeleteAndWait(t, obj) })
	return obj
}

func TestDiscoverCreatesMissingResources(t *testing.T) {
	envtesting.RequireEnv(t)
	ctx := context.Background()
	guests := &guestAPI{guests: map[string]map[string]any{}}
	guests.add("300", "Disc-A")
	guests.add("301", "disc-b")
	existingVM(t, "already-managed", "301")

	dry := newDiscoverer(t, guests, DiscoverOptions{TargetNamespace: envtesting.Namespace})
	res, err := dry.Pass(ctx)
	if err != nil || len(res.Errors) > 0 || res.Managed != 1 || len(res.Objects) != 1 || res.Interval != api.DefaultDiscoveryInterval {
		t.Fatalf("dry pass = %+v, %v", res, err)
	}
	if envtesting.Fetch(t, vmObject("disc-a-300")) != nil {
		t.Fatal("a pass without Apply created a resource")
	}

	d := newDiscoverer(t, guests, DiscoverOptions{TargetNamespace: envtesting.Namespace, Apply: true})
	if res, err = d.Pass(ctx); err != nil || len(res.Errors) > 0 || len(res.Objects) != 1 {
		t.Fatalf("applied pass = %+v, %v", res, err)
	}
	got := envtesting.Fetch(t, vmObject("disc-a-300"))
	if got == nil {
		t.Fatal("disc-a-300 was not created")
	}
	if pc := envtesting.Fetch(t, discoveryConfig("proxmox", nil)); !envtesting.ConditionIs(pc, api.ConditionDiscovered, "True", reasonDiscoveryComplete) {
		t.Fatalf("ProviderConfig status after a complete pass = %v", pc.Object["status"])
	}
	t.Cleanup(func() { envtesting.DeleteAndWait(t, got) })
	spec, _, _ := unstructured.NestedMap(got.Object, "spec")
	fp, _ := spec["forProvider"].(map[string]any)
	if got.GetAnnotations()[api.AnnotationExternalName] != "300" || got.GetLabels()[api.LabelDiscoveredBy] != "proxmox" ||
		spec["driftPolicy"] != "Alert" || spec["deletionPolicy"] != api.DeletionOrphan || spec["providerConfigRef"] != "proxmox" ||
		fp["name"] != "Disc-A" || fp["storage"] != "local-lvm" || fp["state"] != nil {
		t.Fatalf("created resource = %v", got.Object)
	}

	// A second pass finds both guests managed, and reads neither of them again.
	reads := guests.reads
	if res, err = d.Pass(ctx); err != nil || len(res.Objects) != 0 || res.Managed != 2 || guests.reads != reads {
		t.Fatalf("second pass = %+v, %v, after %d reads of managed guests", res, err, guests.reads-reads)
	}

	// A guest whose name another resource holds is reported, and the others go on.
	existingVM(t, "taken-302", "999")
	guests.add("302", "taken")
	guests.add("303", "disc-d")
	res, err = d.Pass(ctx)
	if err != nil || len(res.Objects) != 1 || len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Error(), "already exists for another object") {
		t.Fatalf("pass with a name conflict = %+v, %v", res, err)
	}
	t.Cleanup(func() { envtesting.DeleteAndWait(t, vmObject("disc-d-303")) })
	if pc := envtesting.Fetch(t, discoveryConfig("proxmox", nil)); !envtesting.ConditionIs(pc, api.ConditionDiscovered, "False", reasonDiscoveryIncomplete) {
		t.Fatalf("ProviderConfig status after an incomplete pass = %v", pc.Object["status"])
	}
}

func TestDiscoverExcludesAndWaits(t *testing.T) {
	envtesting.RequireEnv(t)
	ctx := context.Background()
	guests := &guestAPI{guests: map[string]map[string]any{}}
	guests.add("400", "left-alone")
	guests.add("401", "same-name")
	guests.add("402", "same-name")
	pc := discoveryConfig("pve-exclude", map[string]any{
		"mode": api.DiscoveryOnce, "namespace": envtesting.Namespace,
		"exclude": []any{map[string]any{"resource": "virtual-machine", "externalNames": []any{"400"}}},
	})
	envtesting.Create(t, pc)
	t.Cleanup(func() { _ = envtesting.Client.Delete(ctx, pc) })

	// The excluded guest is neither read nor taken over, and two guests of the same name get a resource each.
	dry := newDiscoverer(t, guests, DiscoverOptions{ProviderConfig: "pve-exclude"})
	res, err := dry.Pass(ctx)
	if err != nil || len(res.Errors) > 0 || res.Excluded != 1 || len(res.Objects) != 2 ||
		res.Objects[0].GetName() == res.Objects[1].GetName() || guests.reads != 2 {
		t.Fatalf("pass with an exclusion = %+v, %v, after %d reads", res, err, guests.reads)
	}

}

// A create whose result is unknown may be any guest, so every unknown guest waits, under one error that names the resource.
func TestDiscoverWaitsForPendingCreate(t *testing.T) {
	guests := &guestAPI{guests: map[string]map[string]any{}}
	guests.add("500", "a")
	guests.add("501", "b")
	// The fake client checks no schema, which lets a guest without vmid stand for a kind whose identifier the API assigns.
	pending := envtesting.ManagedObject(vmGVK, "interrupted", "proxmox", map[string]any{"node": "pve1"}, nil)
	pending.SetAnnotations(map[string]string{api.AnnotationCreatePending: "2026-01-01T00:00:00Z"})
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "proxmox", Namespace: controllerNamespace}, Data: map[string][]byte{"value": []byte(pveToken)}}
	pc := selfHostedConfig("proxmox", "https://pve.example.internal:8006/api2/json")
	c := fake.NewClientBuilder().WithScheme(clientgoscheme.Scheme).WithObjects(secret, pc, pending).Build()
	set, err := descriptor.Load("../../providers", []string{"proxmox/virtual-machine"})
	if err != nil {
		t.Fatal(err)
	}
	transport := handlerTransport{guests}
	d, err := NewDiscoverer(c, set, DiscoverOptions{
		Namespace: controllerNamespace, ProviderConfig: "proxmox", TargetNamespace: envtesting.Namespace, Transport: transport, InsecureTransport: transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.Pass(context.Background())
	if err != nil || len(res.Objects) != 0 || len(res.Errors) != 1 || guests.reads != 0 ||
		!strings.Contains(res.Errors[0].Error(), "2 external objects wait: "+envtesting.Namespace+"/interrupted") {
		t.Fatalf("pass with a pending create = %+v, %v, after %d reads", res, err, guests.reads)
	}
}

func TestOutcome(t *testing.T) {
	obj := []*unstructured.Unstructured{{}}
	tests := []struct {
		name   string
		res    Result
		err    error
		ok     bool
		reason string
		want   string
	}{
		{"complete", Result{Objects: obj, Managed: 2, Excluded: 3}, nil, true, reasonDiscoveryComplete, "1 created, 2 already managed, 3 excluded"},
		{"incomplete", Result{Errors: []error{errors.New("object 7: refused")}}, nil, false, reasonDiscoveryIncomplete, "1 not taken over"},
		{"failed", Result{}, errors.New("no namespace"), false, reasonDiscoveryFailed, "no namespace"},
	}
	for _, tt := range tests {
		ok, reason, message := outcome(tt.res, tt.err)
		if ok != tt.ok || reason != tt.reason || !strings.Contains(message, tt.want) {
			t.Errorf("%s: outcome() = %v, %q, %q", tt.name, ok, reason, message)
		}
	}
}

func TestClaimedID(t *testing.T) {
	set, err := descriptor.Load("../../providers", []string{"proxmox/virtual-machine", "unifi/network"})
	if err != nil {
		t.Fatal(err)
	}
	// A guest identifier derives from the spec, so a create in progress already claims it; UniFi assigns its own.
	want := map[string]string{"proxmox/virtual-machine": "201", "unifi/network": ""}
	for _, r := range set.Resources {
		obj := envtesting.ManagedObject(vmGVK, "new", "pc", map[string]any{"vmid": int64(201)}, nil)
		if got := claimedID(context.Background(), obj, engine.Call{Resource: r}); got != want[r.Key()] {
			t.Errorf("%s: claimedID() = %q, want %q", r.Key(), got, want[r.Key()])
		}
		obj.SetAnnotations(map[string]string{api.AnnotationExternalName: "x"})
		if got := claimedID(context.Background(), obj, engine.Call{Resource: r}); got != "x" {
			t.Errorf("%s: claimedID() = %q, want the recorded name", r.Key(), got)
		}
	}
}

func TestDiscoverErrors(t *testing.T) {
	envtesting.RequireEnv(t)
	ctx := context.Background()
	guests := &guestAPI{guests: map[string]map[string]any{}}
	if _, err := newDiscoverer(t, guests, DiscoverOptions{}).Pass(ctx); err == nil || !strings.Contains(err.Error(), "sets no discovery.namespace") {
		t.Fatalf("pass without a namespace error = %v", err)
	}
	if _, err := newDiscoverer(t, guests, DiscoverOptions{ProviderConfig: "nope", TargetNamespace: envtesting.Namespace}).Pass(ctx); !apierrors.IsNotFound(err) {
		t.Fatalf("pass with a missing ProviderConfig error = %v", err)
	}
	res, err := newDiscoverer(t, guests, DiscoverOptions{TargetNamespace: "other"}).Pass(ctx)
	if err != nil || len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Error(), `does not allow namespace "other"`) {
		t.Fatalf("pass in a namespace the ProviderConfig refuses = %+v, %v", res, err)
	}
	if _, err := newDiscoverer(t, guests, DiscoverOptions{ProviderConfig: "aws", TargetNamespace: envtesting.Namespace}).Pass(ctx); err == nil ||
		!strings.Contains(err.Error(), `no enabled resource of provider "aws"`) {
		t.Fatalf("pass of a provider without discovery error = %v", err)
	}
	if _, err := NewDiscoverer(envtesting.Client, &descriptor.Set{}, DiscoverOptions{}); err == nil {
		t.Fatal("NewDiscoverer() accepted empty options")
	}
}

// discoveryConfig builds a proxmox ProviderConfig whose spec.discovery is discovery.
func discoveryConfig(name string, discovery map[string]any) *unstructured.Unstructured {
	pc := selfHostedConfig("proxmox", "https://pve.example.internal:8006/api2/json")
	pc.SetName(name)
	if discovery != nil {
		_ = unstructured.SetNestedMap(pc.Object, discovery, "spec", "discovery")
	}
	return pc
}

// workload fetches a Job or a Deployment of the controller namespace, or returns false.
func workload(t *testing.T, obj client.Object, name string) bool {
	t.Helper()
	err := envtesting.Client.Get(context.Background(), client.ObjectKey{Namespace: controllerNamespace, Name: name}, obj)
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestDiscoveryWorkloads(t *testing.T) {
	envtesting.RequireEnv(t)
	pc := discoveryConfig("pve-discovery", map[string]any{"mode": api.DiscoveryOnce, "namespace": envtesting.Namespace})
	envtesting.Create(t, pc)
	t.Cleanup(func() { _ = envtesting.Client.Delete(context.Background(), pc) })
	name := workloadName("pve-discovery")

	var job batchv1.Job
	envtesting.WaitFor(t, "the discovery Job", func() bool { return workload(t, &job, name) })
	c := job.Spec.Template.Spec.Containers[0]
	if c.Image != testImage || job.Spec.Template.Spec.ServiceAccountName != "kbridge" || job.OwnerReferences[0].Name != "pve-discovery" ||
		!slices.Equal(c.Args, []string{"discover", "--descriptors=/providers", "--namespace=kbridge", "--provider-config=pve-discovery", "--apply"}) {
		t.Fatalf("Job = %+v", job)
	}
	hash := job.Annotations[api.AnnotationDiscoveryHash]

	// New settings replace the Job, which then runs again.
	setDiscovery(t, pc, func(d map[string]any) { d["resources"] = []any{"virtual-machine"} })
	envtesting.WaitFor(t, "the Job replaced", func() bool {
		return workload(t, &job, name) && job.Annotations[api.AnnotationDiscoveryHash] != hash
	})

	setDiscovery(t, pc, func(d map[string]any) { d["mode"] = api.DiscoveryContinuous })
	var dep appsv1.Deployment
	envtesting.WaitFor(t, "the Deployment, without the Job", func() bool {
		return workload(t, &dep, name) && !workload(t, &batchv1.Job{}, name)
	})
	if args := dep.Spec.Template.Spec.Containers[0].Args; !slices.Contains(args, "--watch") || *dep.Spec.Replicas != 1 {
		t.Fatalf("Deployment = %+v", dep)
	}
	hash = dep.Annotations[api.AnnotationDiscoveryHash]
	setDiscovery(t, pc, func(d map[string]any) { d["interval"] = "2m" })
	envtesting.WaitFor(t, "the Deployment updated", func() bool {
		return workload(t, &dep, name) && dep.Annotations[api.AnnotationDiscoveryHash] != hash
	})

	if err := envtesting.Edit(t, pc, func(o *unstructured.Unstructured) { unstructured.RemoveNestedField(o.Object, "spec", "discovery") }); err != nil {
		t.Fatal(err)
	}
	envtesting.WaitFor(t, "the Deployment removed", func() bool { return !workload(t, &appsv1.Deployment{}, name) })
}

// setDiscovery changes spec.discovery of a ProviderConfig.
func setDiscovery(t *testing.T, pc *unstructured.Unstructured, change func(map[string]any)) {
	t.Helper()
	if err := envtesting.Edit(t, pc, func(o *unstructured.Unstructured) {
		d, _, _ := unstructured.NestedMap(o.Object, "spec", "discovery")
		change(d)
		_ = unstructured.SetNestedMap(o.Object, d, "spec", "discovery")
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoveryNamespaceMustBeAllowed(t *testing.T) {
	envtesting.RequireEnv(t)
	pc := discoveryConfig("pve-refused", map[string]any{"mode": api.DiscoveryOnce, "namespace": "other"})
	if err := envtesting.Client.Create(context.Background(), pc); err == nil || !strings.Contains(err.Error(), "must be one of allowedNamespaces") {
		t.Fatalf("Create() error = %v, want the namespace refused", err)
	}
	pc = discoveryConfig("pve-refused", map[string]any{"mode": api.DiscoveryContinuous, "namespace": envtesting.Namespace, "interval": "30s"})
	if err := envtesting.Client.Create(context.Background(), pc); err == nil || !strings.Contains(err.Error(), "at least 1m") {
		t.Fatalf("Create() error = %v, want the interval refused", err)
	}
}
