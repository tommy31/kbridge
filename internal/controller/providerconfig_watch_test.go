package controller

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"

	"kbridge/internal/envtesting"
)

// awsConfig builds an AWS ProviderConfig under its own name, with the seeded credentials and the namespaces it allows.
func awsConfig(name string, namespaces ...any) *unstructured.Unstructured {
	pc := providerConfig("aws", "aws", nil)
	pc.SetName(name)
	_ = unstructured.SetNestedSlice(pc.Object, namespaces, "spec", "allowedNamespaces")
	return pc
}

// TestResourceSyncsWhenItsProviderConfigAppears covers a resource applied before its ProviderConfig. The wait is far
// shorter than the drift interval, so only the creation of the ProviderConfig can start the sync that succeeds.
func TestResourceSyncsWhenItsProviderConfigAppears(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(s3GVK, "early", "late", s3ForProvider("kb-early", nil), nil)
	envtesting.Create(t, obj)
	waitCondition(t, obj, "False", "ProviderConfigError")
	pc := awsConfig("late", testNamespace)
	envtesting.Create(t, pc)
	waitSynced(t, obj)
	if _, ok := cloud.s3.bucket("kb-early"); !ok {
		t.Fatal("the resource is synced without its bucket")
	}
	envtesting.DeleteAndWait(t, obj)
	envtesting.DeleteAndWait(t, pc)
}

// TestResourceSyncsWhenItsProviderConfigChanges covers a ProviderConfig whose spec refuses the resource until it is corrected.
func TestResourceSyncsWhenItsProviderConfigChanges(t *testing.T) {
	envtesting.RequireEnv(t)
	pc := awsConfig("narrow", "other")
	envtesting.Create(t, pc)
	obj := envtesting.ManagedObject(s3GVK, "widened", "narrow", s3ForProvider("kb-widened", nil), nil)
	envtesting.Create(t, obj)
	waitCondition(t, obj, "False", "ProviderConfigError")
	if err := envtesting.Edit(t, pc, func(cur *unstructured.Unstructured) {
		_ = unstructured.SetNestedSlice(cur.Object, []any{"other", testNamespace}, "spec", "allowedNamespaces")
	}); err != nil {
		t.Fatal(err)
	}
	waitSynced(t, obj)
	envtesting.DeleteAndWait(t, obj)
	envtesting.DeleteAndWait(t, pc)
}

// TestDeletionResumesWhenItsProviderConfigReturns covers a ProviderConfig deleted before its resources: the deletion
// that failed without it goes on as soon as it exists again.
func TestDeletionResumesWhenItsProviderConfigReturns(t *testing.T) {
	envtesting.RequireEnv(t)
	pc := awsConfig("returning", testNamespace)
	envtesting.Create(t, pc)
	obj := envtesting.ManagedObject(s3GVK, "kept", "returning", s3ForProvider("kb-kept", nil), nil)
	envtesting.Create(t, obj)
	waitSynced(t, obj)
	envtesting.DeleteAndWait(t, pc)
	// The controller reads the ProviderConfig from its cache, so the resource is poked until a sync misses it.
	envtesting.WaitFor(t, "a sync without the ProviderConfig", func() bool {
		poke(t, obj)
		return envtesting.ConditionIs(envtesting.Fetch(t, obj), condSynced, "False", "ProviderConfigError")
	})
	if err := envtesting.Client.Delete(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	// Asking for the deletion increments the generation, so a condition of that generation comes from the failed deletion.
	waitState(t, obj, "a deletion refused without the ProviderConfig", func(cur *unstructured.Unstructured) bool {
		if cur == nil || cur.GetDeletionTimestamp().IsZero() {
			return false
		}
		conds, _, _ := unstructured.NestedSlice(cur.Object, "status", "conditions")
		for _, c := range conds {
			if m, _ := c.(map[string]any); m["type"] == condSynced {
				return m["reason"] == "ProviderConfigError" && m["observedGeneration"] == cur.GetGeneration()
			}
		}
		return false
	})
	if _, ok := cloud.s3.bucket("kb-kept"); !ok {
		t.Fatal("the bucket was deleted without its ProviderConfig")
	}
	pc = awsConfig("returning", testNamespace)
	envtesting.Create(t, pc)
	envtesting.WaitFor(t, "kept deleted", func() bool { return envtesting.Fetch(t, obj) == nil })
	if _, ok := cloud.s3.bucket("kb-kept"); ok {
		t.Fatal("the bucket survived the deletion of its resource")
	}
	envtesting.DeleteAndWait(t, pc)
}

func TestProviderConfigChange(t *testing.T) {
	at := func(generation int64) *unstructured.Unstructured {
		pc := awsConfig("aws")
		pc.SetGeneration(generation)
		return pc
	}
	if !providerConfigChange.Create(event.CreateEvent{Object: at(1)}) {
		t.Error("the creation of a ProviderConfig is ignored")
	}
	if !providerConfigChange.Update(event.UpdateEvent{ObjectOld: at(1), ObjectNew: at(2)}) {
		t.Error("a spec change of a ProviderConfig is ignored")
	}
	if providerConfigChange.Update(event.UpdateEvent{ObjectOld: at(1), ObjectNew: at(1)}) {
		t.Error("a status write on a ProviderConfig requeues its resources")
	}
	if providerConfigChange.Delete(event.DeleteEvent{Object: at(1)}) {
		t.Error("the deletion of a ProviderConfig requeues its resources")
	}
}

func TestDependents(t *testing.T) {
	uses := envtesting.ManagedObject(s3GVK, "uses", "aws", nil, nil)
	other := envtesting.ManagedObject(s3GVK, "other", "aws-prod", nil, nil)
	r := &Reconciler{client: fake.NewClientBuilder().WithObjects(uses, other).Build(), gvk: s3GVK}
	got := r.dependents(context.Background(), awsConfig("aws"))
	if len(got) != 1 || got[0].NamespacedName != (managed{obj: uses}).key() {
		t.Fatalf("dependents() = %v, want only %s", got, uses.GetName())
	}
}
