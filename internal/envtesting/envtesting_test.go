package envtesting

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"kbridge/internal/api"
)

var widgetGVK = schema.GroupVersionKind{Group: "test.kbridge.io", Version: "v1alpha1", Kind: "Widget"}

// useFakeClient points the helpers at an in-memory API for the duration of the test.
func useFakeClient(t *testing.T) {
	t.Helper()
	prev := Client
	Client = fake.NewClientBuilder().Build()
	t.Cleanup(func() { Client = prev })
}

func TestRequireEnvSkipsWithoutAPIServer(t *testing.T) {
	prev := Client
	Client = nil
	t.Cleanup(func() { Client = prev })
	t.Run("skips", func(st *testing.T) {
		RequireEnv(st)
		st.Error("RequireEnv did not skip without a client")
	})
}

func TestManagedObject(t *testing.T) {
	obj := ManagedObject(widgetGVK, "w", "pc", map[string]any{"size": "1"}, map[string]any{"deletionPolicy": "Orphan"})
	spec := obj.Object["spec"].(map[string]any)
	if obj.GetName() != "w" || obj.GetNamespace() != Namespace || obj.GetKind() != "Widget" ||
		spec["providerConfigRef"] != "pc" || spec["deletionPolicy"] != "Orphan" {
		t.Fatalf("ManagedObject() = %+v", obj)
	}
}

func TestConditionIs(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"conditions": []any{
		map[string]any{"type": "Synced", "status": "True", "reason": "Synced"},
	}}}}
	if !ConditionIs(obj, "Synced", "True", "") || !ConditionIs(obj, "Synced", "True", "Synced") {
		t.Fatal("ConditionIs() misses a matching condition")
	}
	if ConditionIs(obj, "Synced", "False", "") || ConditionIs(obj, "Synced", "True", "Other") || ConditionIs(obj, "Ready", "True", "") {
		t.Fatal("ConditionIs() accepts a condition that does not match")
	}
	if ConditionIs(nil, "Synced", "True", "") {
		t.Fatal("ConditionIs(nil) reports a condition")
	}
}

func TestCreateEditFetchAndDelete(t *testing.T) {
	useFakeClient(t)
	obj := ManagedObject(widgetGVK, "w", "pc", map[string]any{}, nil)
	Create(t, obj)
	if Fetch(t, obj) == nil {
		t.Fatal("Fetch() lost the created object")
	}
	if err := Edit(t, obj, func(cur *unstructured.Unstructured) { cur.SetAnnotations(map[string]string{"a": "b"}) }); err != nil {
		t.Fatal(err)
	}
	if Fetch(t, obj).GetAnnotations()["a"] != "b" {
		t.Fatal("Edit() did not persist the change")
	}
	WaitFor(t, "the object", func() bool { return Fetch(t, obj) != nil })
	DeleteAndWait(t, obj)
	if Fetch(t, obj) != nil {
		t.Fatal("DeleteAndWait() kept the object")
	}
}

func TestDeleteMissingObjectIsNotAnError(t *testing.T) {
	useFakeClient(t)
	DeleteAndWait(t, ManagedObject(widgetGVK, "gone", "pc", nil, nil))
}

func TestWaitStateHelpersAreAvailable(t *testing.T) {
	if api.ConditionDiscovered == "" {
		t.Fatal("the condition names of the API are empty")
	}
}
