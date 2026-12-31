// Package envtesting runs the envtest API server of the controller test suites and waits for the objects the tests change.
// It is imported only by test files.
package envtesting

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"kbridge/internal/descriptor"
	"kbridge/internal/gen"
)

// Namespace is the namespace where the tests create their managed resources.
const Namespace = "web"

// waitTimeout bounds how long WaitFor and the state helpers poll.
const waitTimeout = 30 * time.Second

// Client talks to the API server that Start runs; it is nil until Start succeeds.
var Client client.Client

// Start runs an API server with the CRDs of set, sets Client, and returns its configuration and the function that stops it.
func Start(set *descriptor.Set) (*rest.Config, func(), error) {
	objs, err := gen.Manifests(set, gen.Options{Namespace: "kbridge", ServiceAccount: "kbridge"})
	if err != nil {
		return nil, nil, err
	}
	env := &envtest.Environment{}
	for _, o := range objs {
		if c, ok := o.(*apiextv1.CustomResourceDefinition); ok {
			env.CRDs = append(env.CRDs, c)
		}
	}
	cfg, err := env.Start()
	if err != nil {
		return nil, nil, err
	}
	scheme := runtime.NewScheme()
	if err := errors.Join(clientgoscheme.AddToScheme(scheme), apiextv1.AddToScheme(scheme)); err != nil {
		return nil, nil, errors.Join(err, env.Stop())
	}
	if Client, err = client.New(cfg, client.Options{Scheme: scheme}); err != nil {
		return nil, nil, errors.Join(err, env.Stop())
	}
	return cfg, func() { _ = env.Stop() }, nil
}

// RequireEnv skips integration tests when envtest is not configured.
func RequireEnv(t *testing.T) {
	t.Helper()
	if Client == nil {
		t.Skip("KUBEBUILDER_ASSETS is not set; make test sets it to run the envtest integration tests")
	}
}

// ManagedObject builds a managed resource in the test namespace.
func ManagedObject(gvk schema.GroupVersionKind, name, providerConfig string, forProvider, spec map[string]any) *unstructured.Unstructured {
	full := map[string]any{"providerConfigRef": providerConfig, "forProvider": forProvider}
	maps.Copy(full, spec)
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": full}}
	obj.SetGroupVersionKind(gvk)
	obj.SetName(name)
	obj.SetNamespace(Namespace)
	return obj
}

// Fetch returns the current object, or nil when it no longer exists.
func Fetch(t *testing.T, obj *unstructured.Unstructured) *unstructured.Unstructured {
	t.Helper()
	cur := &unstructured.Unstructured{}
	cur.SetGroupVersionKind(obj.GroupVersionKind())
	err := Client.Get(context.Background(), client.ObjectKeyFromObject(obj), cur)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return cur
}

// WaitFor polls cond until it holds or the timeout expires.
func WaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ConditionIs reports whether obj has a condition with the given status and, when set, reason.
func ConditionIs(obj *unstructured.Unstructured, condType, value, reason string) bool {
	if obj == nil {
		return false
	}
	conds, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if m["type"] == condType {
			return m["status"] == value && (reason == "" || m["reason"] == reason)
		}
	}
	return false
}

// Edit retries on conflict, because the controller writes the status concurrently.
func Edit(t *testing.T, obj *unstructured.Unstructured, change func(*unstructured.Unstructured)) error {
	t.Helper()
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cur := Fetch(t, obj)
		change(cur)
		return Client.Update(context.Background(), cur)
	})
}

// Create creates obj and fails the test when the API refuses it.
func Create(t *testing.T, obj *unstructured.Unstructured) {
	t.Helper()
	if err := Client.Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
}

// DeleteAndWait deletes obj and waits until the finalizer released it.
func DeleteAndWait(t *testing.T, obj *unstructured.Unstructured) {
	t.Helper()
	if err := Client.Delete(context.Background(), obj); client.IgnoreNotFound(err) != nil {
		t.Fatal(err)
	}
	WaitFor(t, obj.GetName()+" deleted", func() bool { return Fetch(t, obj) == nil })
}
