package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/yaml"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/envtesting"
)

const (
	controllerNamespace = "kbridge"
	testNamespace       = envtesting.Namespace
	waitTimeout         = 30 * time.Second
	testImage           = "registry.example/kbridge:test"
)

var (
	cloud     *fakeCloud
	s3GVK     = schema.GroupVersionKind{Group: "s3.aws.kbridge.io", Version: "v1alpha1", Kind: "Bucket"}
	r2GVK     = schema.GroupVersionKind{Group: "r2.cloudflare.kbridge.io", Version: "v1alpha1", Kind: "Bucket"}
	dnsGVK    = schema.GroupVersionKind{Group: "dns.cloudflare.kbridge.io", Version: "v1alpha1", Kind: "Record"}
	pveGVK    = schema.GroupVersionKind{Group: "storage.proxmox.kbridge.io", Version: "v1alpha1", Kind: "Storage"}
	storeGVK  = schema.GroupVersionKind{Group: "secretsstore.cloudflare.kbridge.io", Version: "v1alpha1", Kind: "StoreSecret"}
	widgetGVK = schema.GroupVersionKind{Group: "test.kbridge.io", Version: "v1alpha1", Kind: "Widget"}
	// widgetSettingsGVK is a fixture kind for settings that exist once, under a name that the spec gives.
	widgetSettingsGVK = schema.GroupVersionKind{Group: "test.kbridge.io", Version: "v1alpha1", Kind: "WidgetSettings"}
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

// startSuite runs the shipped descriptors against the fake cloud; the returned function stops everything in reverse order.
func startSuite() (func(), error) {
	set, err := loadDescriptors()
	if err != nil {
		return nil, err
	}
	cfg, stopEnv, err := envtesting.Start(set)
	if err != nil {
		return nil, err
	}
	var stops []func()
	stop := func() {
		for i := len(stops) - 1; i >= 0; i-- {
			stops[i]()
		}
		stopEnv()
	}
	if err := startManager(cfg, set, &stops); err != nil {
		stop()
		return nil, err
	}
	return stop, nil
}

// loadDescriptors adds the widget fixture, an API that assigns identifiers on create, to the shipped providers.
func loadDescriptors() (*descriptor.Set, error) {
	set, err := descriptor.Load("../../providers", nil)
	if err != nil {
		return nil, err
	}
	widgets, err := descriptor.Load("../providertest/testdata/widgets", nil)
	if err != nil {
		return nil, err
	}
	set.Resources = append(set.Resources, widgets.Resources...)
	return set, nil
}

// startManager runs the controllers and seeds namespaces, Secrets and ProviderConfigs.
func startManager(cfg *rest.Config, set *descriptor.Set, stops *[]func()) error {
	ctrl.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	scheme := runtime.NewScheme()
	if err := errors.Join(clientgoscheme.AddToScheme(scheme), apiextv1.AddToScheme(scheme)); err != nil {
		return err
	}
	cloud = newFakeCloud()
	*stops = append(*stops, cloud.srv.Close)
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Client:                 client.Options{Cache: &client.CacheOptions{Unstructured: true}},
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	*stops = append(*stops, func() { cancel(); <-done })
	if err := CheckCRDs(ctx, mgr.GetAPIReader(), set); err != nil {
		close(done)
		return err
	}
	opts := Options{
		Namespace: controllerNamespace, Workers: 2, Transport: cloud.transport(), InsecureTransport: cloud.transport(), CredentialsTTL: time.Minute,
	}
	if err := Setup(mgr, set, opts); err != nil {
		close(done)
		return err
	}
	go func() {
		defer close(done)
		_ = mgr.Start(ctx)
	}()
	return seed(ctx)
}

// seed creates the namespaces, credential Secrets and ProviderConfigs the tests use.
func seed(ctx context.Context) error {
	objs := []client.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: controllerNamespace}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "other"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "aws", Namespace: controllerNamespace},
			StringData: map[string]string{"accessKeyId": "AKID", "secretAccessKey": "SECRET"}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cloudflare", Namespace: controllerNamespace},
			StringData: map[string]string{"token": "cf-token"}},
		providerConfig("aws", "aws", nil),
		providerConfig("cloudflare", "cloudflare", map[string]any{"accountId": "acc-1"}),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "proxmox", Namespace: controllerNamespace},
			StringData: map[string]string{"value": pveToken}},
		selfHostedConfig("proxmox", "https://pve.example.internal:8006/api2/json"),
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "widgets", Namespace: controllerNamespace},
			StringData: map[string]string{"token": "widget-token"}},
		providerConfig("widgets", "widgets", nil),
	}
	for _, o := range objs {
		if err := envtesting.Client.Create(ctx, o); err != nil {
			return err
		}
	}
	return nil
}

// providerConfig builds a Secret-backed ProviderConfig limited to the test namespace.
func providerConfig(provider, secret string, values map[string]any) *unstructured.Unstructured {
	spec := map[string]any{
		"provider":          provider,
		"allowedNamespaces": []any{testNamespace},
		"credentials":       map[string]any{"source": api.SourceSecret, "secretRef": map[string]any{"name": secret}},
	}
	if values != nil {
		spec["values"] = values
	}
	pc := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	pc.SetName(provider)
	return pc
}

// selfHostedConfig builds the ProviderConfig of a provider that takes its address from it.
func selfHostedConfig(provider, endpoint string) *unstructured.Unstructured {
	pc := providerConfig(provider, provider, nil)
	_ = unstructured.SetNestedField(pc.Object, endpoint, "spec", "endpoint")
	return pc
}

// s3Bucket builds the forProvider of an S3 bucket in eu-west-3.
func s3ForProvider(bucket string, extra map[string]any) map[string]any {
	fp := map[string]any{"name": bucket, "region": "eu-west-3"}
	maps.Copy(fp, extra)
	return fp
}

// waitState waits until the object satisfies cond and reports its last conditions on timeout.
func waitState(t *testing.T, obj *unstructured.Unstructured, what string, cond func(*unstructured.Unstructured) bool) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		cur := envtesting.Fetch(t, obj)
		if cond(cur) {
			return
		}
		if time.Now().After(deadline) {
			var conds []any
			if cur != nil {
				conds, _, _ = unstructured.NestedSlice(cur.Object, "status", "conditions")
			}
			t.Fatalf("timed out waiting for %s %s; conditions: %v", obj.GetName(), what, conds)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitCondition waits for a Synced condition with the given status and reason.
func waitCondition(t *testing.T, obj *unstructured.Unstructured, value, reason string) {
	t.Helper()
	waitState(t, obj, "Synced="+value+"/"+reason, func(cur *unstructured.Unstructured) bool {
		return envtesting.ConditionIs(cur, condSynced, value, reason)
	})
}

// waitSynced waits until the resource is Ready and Synced.
func waitSynced(t *testing.T, obj *unstructured.Unstructured) {
	t.Helper()
	waitState(t, obj, "ready and synced", func(cur *unstructured.Unstructured) bool {
		return envtesting.ConditionIs(cur, condReady, "True", "") && envtesting.ConditionIs(cur, condSynced, "True", "Synced")
	})
}

// poke changes an annotation so that the controller reconciles now rather than after the drift interval.
func poke(t *testing.T, obj *unstructured.Unstructured) {
	t.Helper()
	if err := envtesting.Edit(t, obj, func(cur *unstructured.Unstructured) {
		ann := cur.GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		ann["test.kbridge.io/poke"] = time.Now().Format(time.RFC3339Nano)
		cur.SetAnnotations(ann)
	}); err != nil {
		t.Fatal(err)
	}
}

// metricValue returns the value of a counter or gauge series from the controller registry.
func metricValue(t *testing.T, name string, labels map[string]string) float64 {
	t.Helper()
	families, err := crmetrics.Registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			got := map[string]string{}
			for _, l := range m.GetLabel() {
				got[l.GetName()] = l.GetValue()
			}
			if maps.Equal(got, labels) {
				return m.GetCounter().GetValue() + m.GetGauge().GetValue()
			}
		}
	}
	return 0
}

// hasEvent reports whether an event with reason was recorded for the named object.
func hasEvent(t *testing.T, name, reason string) bool {
	t.Helper()
	return len(eventNotes(t, name, reason)) > 0
}

// eventNotes returns the messages of the events with reason recorded for the named object.
func eventNotes(t *testing.T, name, reason string) []string {
	t.Helper()
	var events eventsv1.EventList
	if err := envtesting.Client.List(context.Background(), &events, client.InNamespace(testNamespace)); err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, e := range events.Items {
		if e.Regarding.Name == name && e.Reason == reason {
			notes = append(notes, e.Note)
		}
	}
	return notes
}

func TestS3BucketLifecycle(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(s3GVK, "logs", "aws", s3ForProvider("kb-logs", map[string]any{
		"versioning": "Enabled", "tags": map[string]any{"team": "sre"},
	}), nil)
	envtesting.Create(t, obj)
	waitSynced(t, obj)
	b, ok := cloud.s3.bucket("kb-logs")
	if !ok || b.region != "eu-west-3" || b.versioning != "Enabled" || b.tags["team"] != "sre" {
		t.Fatalf("fake bucket = %+v, exists %v", b, ok)
	}
	cur := envtesting.Fetch(t, obj)
	if ann := cur.GetAnnotations(); ann[api.AnnotationExternalName] != "kb-logs" || ann[api.AnnotationCreatePending] != "" {
		t.Fatalf("annotations = %v", ann)
	}
	if tags, _, _ := unstructured.NestedStringMap(cur.Object, "status", "atProvider", "tags"); tags["team"] != "sre" {
		t.Fatalf("status.atProvider.tags = %v", tags)
	}

	if err := envtesting.Edit(t, obj, func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedStringMap(o.Object, map[string]string{"team": "data"}, "spec", "forProvider", "tags")
	}); err != nil {
		t.Fatal(err)
	}
	envtesting.WaitFor(t, "tags updated", func() bool { b, _ := cloud.s3.bucket("kb-logs"); return b.tags["team"] == "data" })
	envtesting.WaitFor(t, "Updated event", func() bool {
		return slices.Contains(eventNotes(t, "logs", "Updated"), "updated external object kb-logs: tags")
	})

	err := envtesting.Edit(t, obj, func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedField(o.Object, "eu-west-1", "spec", "forProvider", "region")
	})
	if err == nil || !strings.Contains(err.Error(), "region is immutable") {
		t.Fatalf("immutable region change error = %v", err)
	}

	envtesting.DeleteAndWait(t, obj)
	if _, ok := cloud.s3.bucket("kb-logs"); ok {
		t.Fatal("the bucket survived the deletion of its resource")
	}
	envtesting.WaitFor(t, "Deleted event", func() bool {
		return slices.Contains(eventNotes(t, "logs", "Deleted"), "deleted external object kb-logs")
	})
}

func TestS3DriftReapply(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(s3GVK, "reapply", "aws", s3ForProvider("kb-reapply", map[string]any{"versioning": "Enabled"}), nil)
	envtesting.Create(t, obj)
	waitSynced(t, obj)
	series := map[string]string{"group": s3GVK.Group, "kind": s3GVK.Kind, "policy": "Reapply"}
	before := metricValue(t, "kbridge_drift_detected_total", series)

	cloud.s3.mutate("kb-reapply", func(b *s3Bucket) { b.versioning = "Suspended" })
	poke(t, obj)
	envtesting.WaitFor(t, "versioning restored", func() bool { b, _ := cloud.s3.bucket("kb-reapply"); return b.versioning == "Enabled" })
	envtesting.WaitFor(t, "drift counted", func() bool { return metricValue(t, "kbridge_drift_detected_total", series) > before })
	envtesting.WaitFor(t, "drift event", func() bool { return hasEvent(t, "reapply", "DriftDetected") })
	waitSynced(t, obj)

	cloud.s3.remove("kb-reapply")
	poke(t, obj)
	envtesting.WaitFor(t, "bucket recreated with versioning", func() bool { b, ok := cloud.s3.bucket("kb-reapply"); return ok && b.versioning == "Enabled" })
	envtesting.DeleteAndWait(t, obj)
}

func TestS3DriftAlert(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(s3GVK, "alert", "aws", s3ForProvider("kb-alert", map[string]any{"tags": map[string]any{"team": "sre"}}),
		map[string]any{"driftPolicy": "Alert"})
	envtesting.Create(t, obj)
	waitSynced(t, obj)

	cloud.s3.mutate("kb-alert", func(b *s3Bucket) { b.tags = map[string]string{"team": "rogue"} })
	poke(t, obj)
	waitCondition(t, obj, "False", "Drifted")
	envtesting.WaitFor(t, "drift event", func() bool {
		return slices.Contains(eventNotes(t, "alert", "DriftDetected"), "changed outside kbridge: tags; drift policy Alert")
	})
	if b, _ := cloud.s3.bucket("kb-alert"); b.tags["team"] != "rogue" {
		t.Fatal("the Alert policy reverted the drift")
	}
	if metricValue(t, "kbridge_resources_drifted", map[string]string{"group": s3GVK.Group, "kind": s3GVK.Kind}) < 1 {
		t.Fatal("the drifted gauge does not count the resource")
	}

	cloud.s3.mutate("kb-alert", func(b *s3Bucket) { b.region = "eu-west-1" })
	poke(t, obj)
	waitCondition(t, obj, "False", "ImmutableDrift")

	cloud.s3.remove("kb-alert")
	poke(t, obj)
	waitCondition(t, obj, "False", "ExternallyDeleted")
	if _, ok := cloud.s3.bucket("kb-alert"); ok {
		t.Fatal("the Alert policy recreated the bucket")
	}
	if _, found, _ := unstructured.NestedMap(envtesting.Fetch(t, obj).Object, "status", "atProvider"); found {
		t.Fatal("status.atProvider still describes the deleted bucket")
	}
	envtesting.WaitFor(t, "external deletion event", func() bool {
		return slices.Contains(eventNotes(t, "alert", "ExternallyDeleted"), "deleted outside kbridge; drift policy Alert")
	})
	envtesting.DeleteAndWait(t, obj)
}

func TestS3OrphanAndAdoption(t *testing.T) {
	envtesting.RequireEnv(t)
	orphan := envtesting.ManagedObject(s3GVK, "orphan", "aws", s3ForProvider("kb-orphan", nil), map[string]any{"deletionPolicy": "Orphan"})
	envtesting.Create(t, orphan)
	waitSynced(t, orphan)
	envtesting.DeleteAndWait(t, orphan)
	if _, ok := cloud.s3.bucket("kb-orphan"); !ok {
		t.Fatal("the Orphan policy deleted the bucket")
	}
	envtesting.WaitFor(t, "Orphaned event", func() bool {
		return slices.Contains(eventNotes(t, "orphan", "Orphaned"), "left external object kb-orphan in place; deletion policy Orphan")
	})
	if hasEvent(t, "orphan", "Deleted") {
		t.Fatal("the Orphan policy reported a deletion")
	}

	adopted := envtesting.ManagedObject(s3GVK, "adopted", "aws", s3ForProvider("kb-orphan", map[string]any{"versioning": "Enabled"}), nil)
	envtesting.Create(t, adopted)
	waitCondition(t, adopted, "False", "AlreadyExists")
	if b, _ := cloud.s3.bucket("kb-orphan"); b.versioning != "" {
		t.Fatal("kbridge changed a bucket it did not adopt")
	}
	if err := envtesting.Edit(t, adopted, func(o *unstructured.Unstructured) {
		o.SetAnnotations(map[string]string{api.AnnotationExternalName: "kb-orphan"})
	}); err != nil {
		t.Fatal(err)
	}
	waitSynced(t, adopted)
	if b, _ := cloud.s3.bucket("kb-orphan"); b.versioning != "Enabled" {
		t.Fatal("the adopted bucket did not converge")
	}
	envtesting.DeleteAndWait(t, adopted)
}

func TestR2Bucket(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(r2GVK, "assets", "cloudflare", map[string]any{
		"name": "kb-assets", "jurisdiction": "eu", "locationHint": "weur", "storageClass": "Standard",
	}, nil)
	envtesting.Create(t, obj)
	waitSynced(t, obj)
	b, ok := cloud.r2.bucket("eu/kb-assets")
	if !ok || b.Location != "weur" || b.StorageClass != "Standard" {
		t.Fatalf("fake bucket = %+v, exists %v", b, ok)
	}
	if err := envtesting.Edit(t, obj, func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedField(o.Object, "InfrequentAccess", "spec", "forProvider", "storageClass")
	}); err != nil {
		t.Fatal(err)
	}
	envtesting.WaitFor(t, "storage class updated", func() bool { b, _ := cloud.r2.bucket("eu/kb-assets"); return b.StorageClass == "InfrequentAccess" })
	envtesting.DeleteAndWait(t, obj)
	if _, ok := cloud.r2.bucket("eu/kb-assets"); ok {
		t.Fatal("the R2 bucket survived the deletion of its resource")
	}
}

// TestRecreateRetriesAfterRejectedCreate covers a recreation the API first refuses, as R2 does for a minute after a deletion.
func TestRecreateRetriesAfterRejectedCreate(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(r2GVK, "reborn", "cloudflare", map[string]any{"name": "kb-reborn"}, nil)
	envtesting.Create(t, obj)
	waitSynced(t, obj)

	cloud.r2.deleteOutside("default/kb-reborn")
	poke(t, obj)
	waitCondition(t, obj, "False", "CreateRejected")
	cur := envtesting.Fetch(t, obj)
	if !envtesting.ConditionIs(cur, condReady, "False", "ExternallyDeleted") {
		t.Fatal("Ready does not report the deleted bucket while its recreation is refused")
	}
	if _, found, _ := unstructured.NestedMap(cur.Object, "status", "atProvider"); found {
		t.Fatal("status.atProvider still describes the deleted bucket")
	}

	cloud.r2.unblock("default/kb-reborn")
	poke(t, obj)
	waitSynced(t, obj)
	if _, ok := cloud.r2.bucket("default/kb-reborn"); !ok {
		t.Fatal("the bucket was not recreated once the API accepted it")
	}
	envtesting.DeleteAndWait(t, obj)
}

// TestAdoptExistingRecord covers the adopt annotation on a kind whose identifier the provider assigns.
func TestAdoptExistingRecord(t *testing.T) {
	envtesting.RequireEnv(t)
	adopt := func(fields string) map[string]string { return map[string]string{api.AnnotationAdopt: fields} }
	// adopting builds a record resource that carries the adopt annotation.
	adopting := func(name string, forProvider map[string]any, fields string) *unstructured.Unstructured {
		obj := envtesting.ManagedObject(dnsGVK, name, "cloudflare", forProvider, nil)
		obj.SetAnnotations(adopt(fields))
		return obj
	}
	spec := func(name, content string) map[string]any {
		return map[string]any{"zoneId": dnsZone, "name": name, "type": "A", "content": content, "ttl": int64(300), "proxied": false}
	}

	// A record made outside kbridge is taken over, not duplicated, then converged to the spec.
	id := cloud.dns.seed(map[string]any{"name": "nas.example.com", "type": "A", "content": "192.0.2.9", "ttl": float64(60)})
	before := cloud.dns.createCount()
	nas := adopting("nas", spec("nas.example.com", "192.0.2.10"), "name, type")
	envtesting.Create(t, nas)
	waitSynced(t, nas)
	if got := envtesting.Fetch(t, nas).GetAnnotations()[api.AnnotationExternalName]; got != id {
		t.Fatalf("external name %q, want the existing record %s", got, id)
	}
	if n := cloud.dns.createCount() - before; n != 0 {
		t.Fatalf("%d create requests; an adoption must not create", n)
	}
	if rec, _ := cloud.dns.record(id); rec["content"] != "192.0.2.10" {
		t.Fatalf("adopted record = %v, want the content of the spec", rec)
	}

	// The record already has a resource: a second one must not manage it too.
	twin := adopting("nas-twin", spec("nas.example.com", "192.0.2.10"), "name,type")
	envtesting.Create(t, twin)
	waitCondition(t, twin, "False", "AdoptionError")

	// Without a matching record, the annotation changes nothing: the record is created.
	fresh := adopting("fresh", spec("fresh.example.com", "192.0.2.11"), "name,type")
	envtesting.Create(t, fresh)
	waitSynced(t, fresh)
	if n := cloud.dns.createCount() - before; n != 1 {
		t.Fatalf("%d create requests, want 1 for the record that did not exist", n)
	}

	// A create that was interrupted left no record with these fields: the lookup proves it, and the record is created.
	retried := adopting("retried", spec("retried.example.com", "192.0.2.12"), "name,type")
	retried.SetAnnotations(map[string]string{api.AnnotationAdopt: "name,type", api.AnnotationCreatePending: "2026-01-01T00:00:00Z"})
	envtesting.Create(t, retried)
	waitSynced(t, retried)
	if n := cloud.dns.createCount() - before; n != 2 {
		t.Fatalf("%d create requests, want 2 with the record of the interrupted create", n)
	}

	// Two records share the name and the type: kbridge does not choose.
	cloud.dns.seed(map[string]any{"name": "pair.example.com", "type": "A", "content": "192.0.2.20"})
	cloud.dns.seed(map[string]any{"name": "pair.example.com", "type": "A", "content": "192.0.2.21"})
	pair := adopting("pair", spec("pair.example.com", "192.0.2.20"), "name,type")
	envtesting.Create(t, pair)
	waitCondition(t, pair, "False", "AdoptionError")
	// A more precise identity picks one of them.
	if err := envtesting.Edit(t, pair, func(o *unstructured.Unstructured) { o.SetAnnotations(adopt("name,type,content")) }); err != nil {
		t.Fatal(err)
	}
	waitSynced(t, pair)

	// A field that the spec does not set, and an empty list, are refused.
	for name, fields := range map[string]string{"unset": "name,comment", "empty": " , "} {
		bad := adopting("bad-"+name, spec("bad-"+name+".example.com", "192.0.2.30"), fields)
		envtesting.Create(t, bad)
		waitCondition(t, bad, "False", "AdoptionError")
		envtesting.DeleteAndWait(t, bad)
	}
	if n := cloud.dns.createCount() - before; n != 2 {
		t.Fatalf("%d create requests at the end, want 2", n)
	}
	for _, obj := range []*unstructured.Unstructured{twin, nas, fresh, retried, pair} {
		envtesting.DeleteAndWait(t, obj)
	}
	if _, ok := cloud.dns.record(id); ok {
		t.Fatal("the adopted record survived the deletion of its resource")
	}
}

// TestDNSRecord covers a record whose identifier Cloudflare assigns.
func TestDNSRecord(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(dnsGVK, "www", "cloudflare", map[string]any{
		"zoneId": dnsZone, "name": "www.example.com", "type": "CNAME", "content": "lb-1.example.net", "proxied": true,
	}, nil)
	envtesting.Create(t, obj)
	waitSynced(t, obj)
	id := envtesting.Fetch(t, obj).GetAnnotations()[api.AnnotationExternalName]
	if rec, ok := cloud.dns.record(id); !ok || rec["proxied"] != true || fmt.Sprint(rec["ttl"]) != "1" {
		t.Fatalf("record %s = %v, exists %v", id, rec, ok)
	}

	if err := envtesting.Edit(t, obj, func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedField(o.Object, "app.example.com", "spec", "forProvider", "name")
		_ = unstructured.SetNestedField(o.Object, "lb-2.example.net", "spec", "forProvider", "content")
	}); err != nil {
		t.Fatal(err)
	}
	envtesting.WaitFor(t, "record renamed", func() bool {
		rec, _ := cloud.dns.record(id)
		return rec["name"] == "app.example.com" && rec["content"] == "lb-2.example.net"
	})

	cloud.dns.mutate(id, func(rec map[string]any) { rec["proxied"] = false; rec["ttl"] = float64(300) })
	poke(t, obj)
	envtesting.WaitFor(t, "proxy restored", func() bool { rec, _ := cloud.dns.record(id); return rec["proxied"] == true })

	if err := envtesting.Edit(t, obj, func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedField(o.Object, "web", "spec", "forProvider", "comment")
	}); err != nil {
		t.Fatal(err)
	}
	envtesting.WaitFor(t, "comment set", func() bool { rec, _ := cloud.dns.record(id); return rec["comment"] == "web" })
	// Cloudflare returns "comment": null once the comment is removed: the null must count as drift.
	cloud.dns.mutate(id, func(rec map[string]any) { rec["comment"] = nil })
	poke(t, obj)
	envtesting.WaitFor(t, "comment restored", func() bool { rec, _ := cloud.dns.record(id); return rec["comment"] == "web" })

	cloud.dns.remove(id)
	poke(t, obj)
	envtesting.WaitFor(t, "record recreated", func() bool {
		next := envtesting.Fetch(t, obj).GetAnnotations()[api.AnnotationExternalName]
		_, ok := cloud.dns.record(next)
		return next != id && ok
	})
	waitSynced(t, obj)
	id = envtesting.Fetch(t, obj).GetAnnotations()[api.AnnotationExternalName]
	envtesting.DeleteAndWait(t, obj)
	if _, ok := cloud.dns.record(id); ok {
		t.Fatal("the record survived the deletion of its resource")
	}
}

func TestDNSRecordValidation(t *testing.T) {
	envtesting.RequireEnv(t)
	tests := []struct {
		name   string
		fields map[string]any
		want   string
	}{
		{"proxied TXT", map[string]any{"type": "TXT", "content": "x", "proxied": true}, "only A, AAAA and CNAME records can be proxied"},
		{"TTL with proxy unset", map[string]any{"ttl": int64(300)}, "needs proxied set to false"},
		{"TTL on proxied", map[string]any{"ttl": int64(300), "proxied": true}, "needs proxied set to false"},
		{"TTL below 30", map[string]any{"ttl": int64(20), "proxied": false}, "between 30 and 86400"},
		{"MX without priority", map[string]any{"type": "MX", "content": "mail.example.net"}, "needs priority"},
		{"priority on A", map[string]any{"priority": int64(5)}, "only MX records have a priority"},
		{"IPv6 in A", map[string]any{"content": "2001:db8::1"}, "IPv4 address"},
		{"non-canonical AAAA", map[string]any{"type": "AAAA", "content": "2001:DB8:0::1"}, "canonical form"},
		{"CNAME with a final dot", map[string]any{"type": "CNAME", "content": "lb.example.net."}, "lowercase host name"},
		{"uppercase CNAME", map[string]any{"type": "CNAME", "content": "LB.example.net"}, "lowercase host name"},
		{"CNAME to itself", map[string]any{"type": "CNAME", "content": "www.example.com"}, "cannot point to itself"},
		{"empty comment", map[string]any{"comment": ""}, "spec.forProvider.comment"},
		{"comment with a new line", map[string]any{"comment": "a\nb"}, "spec.forProvider.comment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fp := map[string]any{"zoneId": dnsZone, "name": "www.example.com", "type": "A", "content": "192.0.2.1"}
			maps.Copy(fp, tt.fields)
			obj := envtesting.ManagedObject(dnsGVK, "invalid", "cloudflare", fp, nil)
			err := envtesting.Client.Create(context.Background(), obj, client.DryRunAll)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("create error = %v, want %q", err, tt.want)
			}
		})
	}
	valid := envtesting.ManagedObject(dnsGVK, "valid", "cloudflare", map[string]any{
		"zoneId": dnsZone, "name": "www.example.com", "type": "AAAA", "content": "2001:db8::1", "ttl": int64(300), "proxied": false,
	}, nil)
	if err := envtesting.Client.Create(context.Background(), valid, client.DryRunAll); err != nil {
		t.Fatalf("a valid record was refused: %v", err)
	}
}

// apiKeySecret builds the Secret a StoreSecret reads, with or without the export annotation.
func apiKeySecret(value string, export bool) *corev1.Secret {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "api-key", Namespace: testNamespace}, StringData: map[string]string{"key": value}}
	if export {
		s.Annotations = map[string]string{api.AnnotationAllowExport: "true"}
	}
	return s
}

func TestStoreSecret(t *testing.T) {
	envtesting.RequireEnv(t)
	ctx := context.Background()
	secret := apiKeySecret("s3cr3t-1", false)
	if err := envtesting.Client.Create(ctx, secret); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = envtesting.Client.Delete(ctx, secret) })
	obj := envtesting.ManagedObject(storeGVK, "api-key", "cloudflare", map[string]any{
		"storeId": storeID, "name": "API_KEY", "scopes": []any{"workers", "ai_gateway"}, "comment": "kbridge test",
		"valueSecretRef": map[string]any{"name": "api-key", "key": "key"},
	}, nil)
	envtesting.Create(t, obj)

	// The owner of the Secret has not allowed its export yet.
	waitCondition(t, obj, "False", "SecretError")
	if fields, _, _ := cloud.secrets.byName("API_KEY"); fields != nil {
		t.Fatal("kbridge created the secret without the export annotation")
	}
	setSecret(t, apiKeySecret("s3cr3t-1", true))
	poke(t, obj)
	waitSynced(t, obj)
	fields, value, patches := cloud.secrets.byName("API_KEY")
	if value != "s3cr3t-1" || fields["comment"] != "kbridge test" {
		t.Fatalf("fake secret = %v, value %q", fields, value)
	}
	raw, err := json.Marshal(envtesting.Fetch(t, obj).Object)
	if err != nil || strings.Contains(string(raw), "s3cr3t") {
		t.Fatalf("the resource holds the secret value: %s", raw)
	}

	// Cloudflare sorts scopes: the order alone must not cause an update.
	poke(t, obj)
	waitSynced(t, obj)
	if _, _, after := cloud.secrets.byName("API_KEY"); after != patches {
		t.Fatalf("scope order alone caused %d update(s)", after-patches)
	}

	setSecret(t, apiKeySecret("s3cr3t-2", true))
	poke(t, obj)
	envtesting.WaitFor(t, "new value sent", func() bool { _, v, _ := cloud.secrets.byName("API_KEY"); return v == "s3cr3t-2" })
	waitSynced(t, obj)

	envtesting.DeleteAndWait(t, obj)
	if fields, _, _ := cloud.secrets.byName("API_KEY"); fields != nil {
		t.Fatal("the secret survived the deletion of its resource")
	}
}

func TestStoreSecretReferenceErrors(t *testing.T) {
	envtesting.RequireEnv(t)
	ctx := context.Background()
	exported := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "exported", Namespace: testNamespace,
		Annotations: map[string]string{api.AnnotationAllowExport: "true"}}, StringData: map[string]string{"key": "x"}}
	if err := envtesting.Client.Create(ctx, exported); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = envtesting.Client.Delete(ctx, exported) })
	tests := []struct{ name, secret, key, want string }{
		{"missing secret", "nope", "key", "secret web/nope not found"},
		{"missing key", "exported", "other", `secret web/exported has no key "other"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj := envtesting.ManagedObject(storeGVK, "ref-"+tt.secret, "cloudflare", map[string]any{
				"storeId": storeID, "name": "REF_" + tt.secret, "scopes": []any{"workers"},
				"valueSecretRef": map[string]any{"name": tt.secret, "key": tt.key},
			}, nil)
			envtesting.Create(t, obj)
			waitState(t, obj, tt.want, func(cur *unstructured.Unstructured) bool {
				return envtesting.ConditionIs(cur, condSynced, "False", "SecretError") && strings.Contains(fmt.Sprint(cur.Object["status"]), tt.want)
			})
		})
	}
}

// setSecret replaces the data and annotations of an existing Secret.
func setSecret(t *testing.T, want *corev1.Secret) {
	t.Helper()
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var cur corev1.Secret
		if err := envtesting.Client.Get(context.Background(), client.ObjectKeyFromObject(want), &cur); err != nil {
			return err
		}
		cur.Annotations, cur.StringData = want.Annotations, want.StringData
		return envtesting.Client.Update(context.Background(), &cur)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestProxmoxStorage(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(pveGVK, "backups", "proxmox", map[string]any{
		"name": "kb-backups", "type": "dir", "path": "/srv/kb-backups", "content": []any{"backup", "iso"},
	}, nil)
	envtesting.Create(t, obj)
	waitSynced(t, obj)
	s, ok := cloud.pve.storage("kb-backups")
	if !ok || s.Path != "/srv/kb-backups" || !slices.Equal(s.Content, []string{"backup", "iso"}) {
		t.Fatalf("fake storage = %+v, exists %v", s, ok)
	}
	// The fake lists content in reverse order, which must not count as drift.
	poke(t, obj)
	waitSynced(t, obj)
	if n := cloud.pve.updateCount(); n != 0 {
		t.Fatalf("content order alone caused %d update(s)", n)
	}
	if err := envtesting.Edit(t, obj, func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedStringSlice(o.Object, []string{"backup", "iso", "snippets"}, "spec", "forProvider", "content")
		_ = unstructured.SetNestedField(o.Object, true, "spec", "forProvider", "disable")
	}); err != nil {
		t.Fatal(err)
	}
	envtesting.WaitFor(t, "content and disable updated", func() bool {
		s, _ := cloud.pve.storage("kb-backups")
		return s.Disable && slices.Equal(s.Content, []string{"backup", "iso", "snippets"})
	})
	// Proxmox fails to delete a missing storage: the delete must check first.
	cloud.pve.remove("kb-backups")
	envtesting.DeleteAndWait(t, obj)
}

func TestProxmoxStorageNotCreatedByKbridge(t *testing.T) {
	envtesting.RequireEnv(t)
	cloud.pve.put("kb-local", pveStorage{Type: "dir", Path: "/var/lib/vz", Content: []string{"iso"}})
	obj := envtesting.ManagedObject(pveGVK, "local", "proxmox", map[string]any{
		"name": "kb-local", "type": "dir", "path": "/var/lib/vz", "content": []any{"iso", "vztmpl"},
	}, nil)
	envtesting.Create(t, obj)
	waitCondition(t, obj, "False", "AlreadyExists")
	envtesting.DeleteAndWait(t, obj)
	if s, ok := cloud.pve.storage("kb-local"); !ok || !slices.Equal(s.Content, []string{"iso"}) {
		t.Fatalf("kbridge changed or deleted a storage it did not create: %+v, exists %v", s, ok)
	}
}

func TestProviderConfigErrors(t *testing.T) {
	envtesting.RequireEnv(t)
	refused := envtesting.ManagedObject(s3GVK, "refused", "aws", s3ForProvider("kb-refused", nil), nil)
	refused.SetNamespace("other")
	envtesting.Create(t, refused)
	waitCondition(t, refused, "False", "ProviderConfigError")
	missing := envtesting.ManagedObject(s3GVK, "missing", "nope", s3ForProvider("kb-missing", nil), nil)
	envtesting.Create(t, missing)
	waitCondition(t, missing, "False", "ProviderConfigError")
	if _, ok := cloud.s3.bucket("kb-refused"); ok {
		t.Fatal("a refused resource created a bucket")
	}
	envtesting.DeleteAndWait(t, refused)
	envtesting.DeleteAndWait(t, missing)
}

func TestProviderConfigEndpointScheme(t *testing.T) {
	envtesting.RequireEnv(t)
	for endpoint, accepted := range map[string]bool{
		"https://app.example.internal/api":          true,
		"http://app.web.svc.cluster.local:6262/api": true,
		"ftp://app.example.internal":                false,
	} {
		pc := selfHostedConfig("proxmox", endpoint)
		pc.SetName("endpoint-scheme")
		_ = unstructured.SetNestedField(pc.Object, true, "spec", "insecureAllowHTTP")
		if err := envtesting.Client.Create(context.Background(), pc, client.DryRunAll); (err == nil) != accepted {
			t.Errorf("endpoint %q: create = %v, accepted want %t", endpoint, err, accepted)
		}
	}
}

func TestCheckCRDs(t *testing.T) {
	envtesting.RequireEnv(t)
	missing := &descriptor.Set{Resources: []*descriptor.Resource{{Spec: descriptor.ResourceSpec{
		CRD: descriptor.CRD{Group: "nope.kbridge.io", Version: "v1alpha1", Kind: "Nope"},
	}}}}
	if err := CheckCRDs(context.Background(), envtesting.Client, missing); err == nil || !strings.Contains(err.Error(), "nopes.nope.kbridge.io") {
		t.Fatalf("missing CRD error = %v", err)
	}
	wrongVersion := &descriptor.Set{Resources: []*descriptor.Resource{{Spec: descriptor.ResourceSpec{
		CRD: descriptor.CRD{Group: s3GVK.Group, Version: "v9", Kind: s3GVK.Kind},
	}}}}
	if err := CheckCRDs(context.Background(), envtesting.Client, wrongVersion); err == nil || !strings.Contains(err.Error(), "does not serve version v9") {
		t.Fatalf("version error = %v", err)
	}
}

func TestFailedCreateWaitsForTheRetryDelay(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(s3GVK, "rejected", "aws", s3ForProvider("kb-rejected", nil), nil)
	before := cloud.s3.createAttempts()
	envtesting.Create(t, obj)
	waitCondition(t, obj, "False", "CreateRejected")
	time.Sleep(3 * time.Second)
	if n := cloud.s3.createAttempts() - before; n > 2 {
		t.Fatalf("%d create attempts in 3s; a rejected create must wait for the next sync", n)
	}
	envtesting.DeleteAndWait(t, obj)
}

// TestInterruptedCreateResumesWithANameFromTheSpec covers settings that exist once: their read needs the name, which
// the spec alone gives, so a create that failed half-way goes on by itself at the next sync.
func TestInterruptedCreateResumesWithANameFromTheSpec(t *testing.T) {
	envtesting.RequireEnv(t)
	cloud.widgets.resetSettings()
	cloud.widgets.failSettingsChanges(true)
	settings := envtesting.ManagedObject(widgetSettingsGVK, "main", "widgets", map[string]any{"theme": "dark"}, nil)
	envtesting.Create(t, settings)
	// The create fails, then the next sync finds the settings under the name of the spec and takes them over: only
	// the change of the theme still fails.
	waitState(t, settings, "taken over while the API fails", func(cur *unstructured.Unstructured) bool {
		return envtesting.ConditionIs(cur, condSynced, "False", "APIError") && cur.GetAnnotations()[api.AnnotationExternalName] == "main"
	})
	cloud.widgets.failSettingsChanges(false)
	poke(t, settings)
	waitSynced(t, settings)
	if theme := cloud.widgets.settingsTheme(); theme != "dark" {
		t.Fatalf("theme %q, want the one of the spec", theme)
	}
	if ann := envtesting.Fetch(t, settings).GetAnnotations(); ann[api.AnnotationExternalName] != "main" || ann[api.AnnotationCreatePending] != "" {
		t.Fatalf("annotations %v, want the name recorded and no pending create", ann)
	}
	envtesting.DeleteAndWait(t, settings)
}

func TestCreatePendingWithServerAssignedID(t *testing.T) {
	envtesting.RequireEnv(t)
	cloud.widgets.loseNextResponse()
	lost := envtesting.ManagedObject(widgetGVK, "lost", "widgets", map[string]any{"name": "lost", "size": int64(1)}, nil)
	envtesting.Create(t, lost)
	envtesting.WaitFor(t, "widget created", func() bool { _, ids := cloud.widgets.stats(); return len(ids) == 1 })
	poke(t, lost)
	waitCondition(t, lost, "False", "CreatePending")
	posts, ids := cloud.widgets.stats()
	if posts != 1 {
		t.Fatalf("%d create requests; a lost create response must not lead to a second create", posts)
	}
	adoptCreated(t, lost, ids[0])
	waitSynced(t, lost)

	big := envtesting.ManagedObject(widgetGVK, "big", "widgets", map[string]any{"name": "big", "size": int64(500)}, nil)
	envtesting.Create(t, big)
	// The API refuses the create: nothing was created, so a corrected spec creates it with no manual step.
	waitCondition(t, big, "False", "CreateRejected")
	if err := envtesting.Edit(t, big, func(o *unstructured.Unstructured) {
		_ = unstructured.SetNestedField(o.Object, int64(5), "spec", "forProvider", "size")
	}); err != nil {
		t.Fatal(err)
	}
	waitSynced(t, big)
	if _, ids = cloud.widgets.stats(); len(ids) != 2 {
		t.Fatalf("widgets %v, want the lost one and the corrected one", ids)
	}

	// A resource whose create was refused holds no object: its deletion completes, and sends no request.
	refused := envtesting.ManagedObject(widgetGVK, "refused", "widgets", map[string]any{"name": "refused", "size": int64(500)}, nil)
	envtesting.Create(t, refused)
	waitCondition(t, refused, "False", "CreateRejected")
	envtesting.DeleteAndWait(t, refused)
	if _, ids = cloud.widgets.stats(); len(ids) != 2 {
		t.Fatalf("widgets %v after the deletion of a refused resource, want 2", ids)
	}
	envtesting.DeleteAndWait(t, lost)
	envtesting.DeleteAndWait(t, big)
	if _, ids = cloud.widgets.stats(); len(ids) != 0 {
		t.Fatalf("widgets %v survived the deletion of their resources", ids)
	}

	// A lost response may have left an object: the deletion waits for someone to say, and names both ways out.
	cloud.widgets.loseNextResponse()
	unknown := envtesting.ManagedObject(widgetGVK, "unknown", "widgets", map[string]any{"name": "unknown", "size": int64(1)}, nil)
	envtesting.Create(t, unknown)
	envtesting.WaitFor(t, "widget created", func() bool { _, ids := cloud.widgets.stats(); return len(ids) == 1 })
	poke(t, unknown)
	waitCondition(t, unknown, "False", "CreatePending")
	if err := envtesting.Client.Delete(context.Background(), unknown); err != nil {
		t.Fatal(err)
	}
	waitState(t, unknown, "a deletion that waits", func(cur *unstructured.Unstructured) bool {
		conds, _, _ := unstructured.NestedSlice(cur.Object, "status", "conditions")
		for _, c := range conds {
			if m, _ := c.(map[string]any); m["type"] == condSynced {
				message, _ := m["message"].(string)
				return m["reason"] == "CreatePending" && strings.Contains(message, "to release the resource")
			}
		}
		return false
	})
	_, ids = cloud.widgets.stats()
	adoptCreated(t, unknown, ids[0])
	envtesting.WaitFor(t, "unknown deleted", func() bool { return envtesting.Fetch(t, unknown) == nil })
	if _, ids = cloud.widgets.stats(); len(ids) != 0 {
		t.Fatalf("widgets %v survived the deletion of an adopted resource", ids)
	}
}

// TestCreateThrottledBeforeAnyWriteIsRetried covers a create that the API throttles before it stores anything: the
// resource is retried by itself, and a resource deleted while its create is throttled is released with no widget left.
func TestCreateThrottledBeforeAnyWriteIsRetried(t *testing.T) {
	envtesting.RequireEnv(t)
	posts, ids := cloud.widgets.stats()
	cloud.widgets.throttleCreates(1000)
	throttled := envtesting.ManagedObject(widgetGVK, "throttled", "widgets", map[string]any{"name": "throttled", "size": int64(1)}, nil)
	envtesting.Create(t, throttled)
	waitCondition(t, throttled, "False", "CreateRejected")
	cloud.widgets.throttleCreates(0)
	waitSynced(t, throttled)
	if n, got := cloud.widgets.stats(); n-posts < 2 || len(got)-len(ids) != 1 {
		t.Fatalf("%d create requests and %d new widgets; want a retried create, and one widget", n-posts, len(got)-len(ids))
	}
	ann := envtesting.Fetch(t, throttled).GetAnnotations()
	if ann[api.AnnotationExternalName] == "" || ann[api.AnnotationCreatePending] != "" {
		t.Fatalf("annotations %v, want the name recorded and no pending create", ann)
	}
	envtesting.DeleteAndWait(t, throttled)

	// The deletion of a resource whose create was throttled releases it: no widget is created and no request is sent.
	_, ids = cloud.widgets.stats()
	cloud.widgets.throttleCreates(1000)
	released := envtesting.ManagedObject(widgetGVK, "released", "widgets", map[string]any{"name": "released", "size": int64(1)}, nil)
	envtesting.Create(t, released)
	waitCondition(t, released, "False", "CreateRejected")
	envtesting.DeleteAndWait(t, released)
	cloud.widgets.throttleCreates(0)
	if _, got := cloud.widgets.stats(); len(got) != len(ids) {
		t.Fatalf("widgets %v after the release, want %v", got, ids)
	}
}

// TestCreateUnavailableStaysPending guards the create whose response is lost behind a server error: the object may
// exist, so the resource waits for its identifier instead of retrying the create.
func TestCreateUnavailableStaysPending(t *testing.T) {
	envtesting.RequireEnv(t)
	_, before := cloud.widgets.stats()
	cloud.widgets.loseNextAs(http.StatusServiceUnavailable)
	unavailable := envtesting.ManagedObject(widgetGVK, "unavailable", "widgets", map[string]any{"name": "unavailable", "size": int64(1)}, nil)
	envtesting.Create(t, unavailable)
	envtesting.WaitFor(t, "widget stored behind the 503", func() bool { _, ids := cloud.widgets.stats(); return len(ids) == len(before)+1 })
	waitCondition(t, unavailable, "False", "CreatePending")
	_, after := cloud.widgets.stats()
	var stored string
	for _, id := range after {
		if !slices.Contains(before, id) {
			stored = id
		}
	}
	adoptCreated(t, unavailable, stored)
	waitSynced(t, unavailable)
	envtesting.DeleteAndWait(t, unavailable)
}

// adoptCreated records id as the external name and clears the pending create mark.
func adoptCreated(t *testing.T, obj *unstructured.Unstructured, id string) {
	t.Helper()
	if err := envtesting.Edit(t, obj, func(o *unstructured.Unstructured) {
		ann := o.GetAnnotations()
		ann[api.AnnotationExternalName] = id
		delete(ann, api.AnnotationCreatePending)
		o.SetAnnotations(ann)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDocExamples(t *testing.T) {
	envtesting.RequireEnv(t)
	files, err := filepath.Glob("../../docs/examples/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("examples %v: %v", files, err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f) // #nosec G304 -- paths come from a glob over docs/examples.
		if err != nil {
			t.Fatal(err)
		}
		obj := &unstructured.Unstructured{}
		if err := yaml.Unmarshal(raw, &obj.Object); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if err := envtesting.Client.Create(context.Background(), obj, client.DryRunAll); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
}

// TestProviderSchemas checks the rules of the CRDs that only the API server evaluates.
func TestProviderSchemas(t *testing.T) {
	envtesting.RequireEnv(t)
	const ha, nas = "automation.homeassistant.kbridge.io", "storage.truenas.kbridge.io"
	list := []any{map[string]any{"trigger": "sun"}, "{{ true }}"}
	blueprint := map[string]any{"path": "a.yaml", "input": map[string]any{"wait": int64(5)}}
	tests := []struct {
		name, group, kind string
		spec              map[string]any
		want              string
	}{
		{"automation with lists", ha, "Automation", map[string]any{"id": "a", "alias": "A", "triggers": list, "conditions": list, "actions": list}, ""},
		{"automation from a blueprint", ha, "Automation", map[string]any{"id": "a", "alias": "A", "useBlueprint": blueprint}, ""},
		{"automation without actions", ha, "Automation", map[string]any{"id": "a", "alias": "A", "triggers": list}, "oneOf"},
		{"automation with both", ha, "Automation", map[string]any{"id": "a", "alias": "A", "triggers": list, "actions": list, "useBlueprint": blueprint}, "oneOf"},
		{"blueprint with conditions", ha, "Automation", map[string]any{"id": "a", "alias": "A", "conditions": list, "useBlueprint": blueprint}, "oneOf"},
		{"script", ha, "Script", map[string]any{"id": "good_night", "alias": "A", "sequence": list}, ""},
		{"script with a reserved identifier", ha, "Script", map[string]any{"id": "reload", "alias": "A", "sequence": list}, "reserves"},
		{"dataset", nas, "Dataset", map[string]any{"name": "tank/Media files/a", "quota": int64(0)}, ""},
		{"pool", nas, "Dataset", map[string]any{"name": "tank"}, ""},
		{"pool to destroy", nas, "Dataset", map[string]any{"name": "tank", "allowDestroy": true}, "cannot be destroyed"},
		{"dataset with a trailing slash", nas, "Dataset", map[string]any{"name": "tank/a/"}, "name"},
		{"small quota", nas, "Dataset", map[string]any{"name": "tank/a", "quota": int64(1024)}, "at least 1 GiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gvk := schema.GroupVersionKind{Group: tt.group, Version: "v1alpha1", Kind: tt.kind}
			err := envtesting.Client.Create(context.Background(), envtesting.ManagedObject(gvk, "schema-check", "pc", tt.spec, nil), client.DryRunAll)
			if (err == nil) != (tt.want == "") || (err != nil && !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("Create() error = %v, want %q", err, tt.want)
			}
		})
	}
}

// kroSamples gives a value to each expression that kro resolves before it creates a kbridge resource.
var kroSamples = map[string]any{
	"${schema.metadata.name}":      "acme",
	"${schema.metadata.namespace}": "web",
	"${schema.spec.prefix}":        "acme-web",
	"${schema.spec.region}":        "eu-west-3",
	"${schema.spec.jurisdiction}":  "eu",
	"${schema.spec.app}":           "acme",
	"${schema.spec.site}":          "acme",
	"${schema.spec.storage}":       "kb-backups",
	"${schema.spec.path}":          "/srv/kb-backups",
	"${schema.spec.zoneId}":        dnsZone,
	"${schema.spec.ingress}":       "web",
	"${schema.spec.vmid}":          int64(201),
	"${schema.spec.node}":          "pve1",
	"${schema.spec.address}":       "192.168.2.11",
	"${schema.spec.storeId}":       storeID,
	"${schema.spec.name}":          "API_KEY",
	"${schema.spec.secret}":        "api-key",
	"${schema.spec.key}":           "value",
	"${schema.spec.routine}":       "evening",
	"${schema.spec.light}":         "light.living_room",
	"${schema.spec.at}":            "21:30:00",
	"${schema.spec.dataset}":       "tank/media",
	"${schema.spec.network}":       "192.168.10.0/24",
	"${schema.spec.tvdbId}":        int64(81189),
	"${schema.spec.tmdbId}":        int64(949),
	"${schema.spec.tag}":           "kids",
	`${script.metadata.annotations["kbridge.io/external-name"]}`:  "evening",
	`${dataset.metadata.annotations["kbridge.io/external-name"]}`: "tank/media",
	"${schema.spec.vlanId}":             int64(99),
	"${schema.spec.gateway}":            "10.99.0.1",
	"${schema.spec.dhcpStart}":          "10.99.0.100",
	"${schema.spec.dhcpStop}":           "10.99.0.254",
	"${ingress.spec.rules[0].host}":     "www.example.com",
	"${zone.status.atProvider.name}":    "Lab",
	"${network.status.atProvider.name}": "Lab",
	"${tag.status.atProvider.label}":    "kids",
	"${schema.spec.github}":             "github",
	"${schema.spec.ref}":                "master",
	"${schema.spec.providerConfig}":     "arr",
	"${schema.spec.deletionPolicy}":     "Delete",
	"${id}":                             "496f355514737f7d83bf7aa4d24f8169",
	`${"cf-" + id}`:                     "cf-496f355514737f7d83bf7aa4d24f8169",
	"${string(size(customFormats))}":    "79",
	`${json.unmarshal(resolved.data.formats)[id]}`: map[string]any{
		"name": "TrueHD Atmos",
		"specifications": []any{map[string]any{
			"name": "TrueHD", "implementation": "ReleaseTitleSpecification", "negate": false, "required": true,
			"settings": map[string]any{"value": "TrueHD"},
		}},
	},
	`${json.unmarshal(selection.data.profiles)[index].id}`:         "d1d67249d3890e49bc12e275d989a7e9",
	`${"qp-" + json.unmarshal(selection.data.profiles)[index].id}`: "qp-d1d67249d3890e49bc12e275d989a7e9",
	`${json.unmarshal(resolved.data.profiles)[index]}`: map[string]any{
		"name": "HD Bluray + WEB", "upgradeAllowed": true, "cutoff": "Bluray-1080p",
		"qualities":    []any{map[string]any{"name": "Bluray-1080p"}, map[string]any{"name": "WEB 1080p", "qualities": []any{"WEBDL-1080p", "WEBRip-1080p"}}},
		"formatScores": map[string]any{"TrueHD Atmos": int64(5000)},
	},
	// The PublishedService and LocalNames examples.
	"${schema.spec.privateProviderConfig}":            "unifi-home-private",
	"${schema.spec.host}":                             "www.example.com",
	"${schema.spec.port}":                             "443",
	"${schema.spec.targetPort}":                       "8443",
	`${schema.spec.proxy + "." + schema.spec.domain}`: "proxy.home.arpa",
	`${service + "." + schema.spec.domain}`:           "nas.home.arpa",
	`${schema.metadata.name + "-" + service}`:         "home-nas",
	// The HomeNetwork example builds one resource for each network and each rule of its lists.
	"${net.name}":               "Servers",
	"${net.vlanId}":             int64(10),
	"${net.gateway}":            "10.10.0.1",
	"${net.dhcpStart}":          "10.10.0.100",
	"${net.dhcpStop}":           "10.10.0.254",
	"${string(size(zones))}":    "3",
	"${string(size(networks))}": "3",
	`${schema.metadata.name + "-" + string(net.vlanId)}`:                      "home-10",
	`${schema.metadata.name + "-" + string(net.vlanId) + "-internet"}`:        "home-10-internet",
	`${"Allow " + net.name + " to the internet"}`:                             "Allow Servers to the internet",
	`${schema.metadata.name + "-rule-" + string(index)}`:                      "home-rule-0",
	"${schema.spec.rules[index].name}":                                        "Allow IoT to the MQTT broker",
	"${schema.spec.rules[index].protocol}":                                    "TCP",
	"${schema.spec.rules[index].from}":                                        "IoT",
	"${schema.spec.rules[index].to}":                                          "Servers",
	"${schema.spec.rules[index].ports}":                                       []any{"1883", "8883"},
	`${has(ingress.status.loadBalancer.ingress[0].hostname) ? "CNAME" : "A"}`: "CNAME",
	"${has(ingress.status.loadBalancer.ingress[0].hostname) ? ingress.status.loadBalancer.ingress[0].hostname : ingress.status.loadBalancer.ingress[0].ip}":                                     "lb-1.example.net",
	`${has(ingress.metadata.annotations) && "dns.kbridge.io/proxied" in ingress.metadata.annotations ? ingress.metadata.annotations["dns.kbridge.io/proxied"] == "true" : schema.spec.proxied}`: true,
}

// TestKroExamples dry-runs the kbridge templates of every ResourceGraphDefinition example against the generated CRDs.
func TestKroExamples(t *testing.T) {
	envtesting.RequireEnv(t)
	files, err := filepath.Glob("../../docs/examples/kro/*-rgd.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("kro examples %v: %v", files, err)
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			if checked := checkKroTemplates(t, f); checked == 0 {
				t.Fatal("the example holds no kbridge template")
			}
		})
	}
}

// checkKroTemplates dry-runs the kbridge templates of an RGD file with sample values and returns how many it checked.
func checkKroTemplates(t *testing.T, file string) int {
	t.Helper()
	raw, err := os.ReadFile(file) // #nosec G304 -- paths come from a glob over docs/examples/kro.
	if err != nil {
		t.Fatal(err)
	}
	var rgd struct {
		Spec struct {
			Resources []struct {
				ID       string         `json:"id"`
				Template map[string]any `json:"template"`
			} `json:"resources"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(raw, &rgd); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, r := range rgd.Spec.Resources {
		obj := &unstructured.Unstructured{Object: r.Template}
		if !strings.HasSuffix(obj.GroupVersionKind().Group, ".kbridge.io") {
			continue
		}
		substituteKro(t, obj.Object)
		if err := envtesting.Client.Create(context.Background(), obj, client.DryRunAll); err != nil {
			t.Fatalf("resource %s: %v", r.ID, err)
		}
		checked++
	}
	return checked
}

// substituteKro replaces the kro expressions of a template with their sample values, and fails on one without a sample.
func substituteKro(t *testing.T, v any) any {
	t.Helper()
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			v[k] = substituteKro(t, e)
		}
	case []any:
		for i, e := range v {
			v[i] = substituteKro(t, e)
		}
	case string:
		if sample, ok := kroSamples[v]; ok {
			return sample
		}
		for expr, sample := range kroSamples {
			v = strings.ReplaceAll(v, expr, fmt.Sprint(sample))
		}
		if strings.Contains(v, "${") {
			t.Fatalf("no sample value for %q", v)
		}
		return v
	}
	return v
}
