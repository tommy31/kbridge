package inventory

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// crd returns a CRD whose stored version is the second one; an empty provider gives one without the label.
func crd(provider, group, kind string) *apiextv1.CustomResourceDefinition {
	c := &apiextv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: strings.ToLower(kind) + "s." + group},
		Spec: apiextv1.CustomResourceDefinitionSpec{
			Group:    group,
			Names:    apiextv1.CustomResourceDefinitionNames{Kind: kind, ListKind: kind + "List"},
			Versions: []apiextv1.CustomResourceDefinitionVersion{{Name: "v1alpha0"}, {Name: "v1alpha1", Storage: true}},
		},
	}
	if provider != "" {
		c.Labels = map[string]string{LabelProvider: provider}
	}
	return c
}

// object returns an object of the given apiVersion and kind.
func object(apiVersion, kind, namespace, name string, content map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: content}
	u.SetAPIVersion(apiVersion)
	u.SetKind(kind)
	u.SetNamespace(namespace)
	u.SetName(name)
	return u
}

// cluster returns a fake cluster whose lists fail when broken is set.
func cluster(t *testing.T, broken bool, objs ...client.Object) client.Reader {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := apiextv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...)
	if broken {
		b = b.WithInterceptorFuncs(interceptor.Funcs{List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return errors.New("refused")
		}})
	}
	return b.Build()
}

func TestKindsAndResources(t *testing.T) {
	ctx := context.Background()
	c := cluster(t, false,
		crd("unifi", "dns.unifi.kbridge.io", "Record"), crd("aws", "s3.aws.kbridge.io", "Bucket"), crd("", "kbridge.io", "ProviderConfig"),
		object("dns.unifi.kbridge.io/v1alpha1", "Record", "web", "nas", map[string]any{}),
		object("dns.unifi.kbridge.io/v1alpha1", "Record", "arr", "radarr", map[string]any{}))
	kinds, err := Kinds(ctx, c)
	if err != nil || len(kinds) != 2 || kinds[0].Provider != "aws" || kinds[1].GVK.String() != "dns.unifi.kbridge.io/v1alpha1, Kind=Record" {
		t.Fatalf("Kinds() = %+v, %v, want Bucket then Record at the stored version", kinds, err)
	}
	for namespace, want := range map[string]int{"": 2, "web": 1, "none": 0} {
		if items, err := Resources(ctx, c, kinds[1], namespace); err != nil || len(items) != want {
			t.Errorf("Resources(%q) = %d items, %v, want %d", namespace, len(items), err, want)
		}
	}
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := Kinds(ctx, cluster(t, false)); err == nil || !strings.Contains(err.Error(), "no kbridge CRD") {
		t.Errorf("Kinds() without kbridge = %v", err)
	}
	broken := cluster(t, true)
	if _, err := Kinds(ctx, broken); err == nil || !strings.Contains(err.Error(), "listing the kbridge CRDs: refused") {
		t.Errorf("Kinds() = %v", err)
	}
	if _, err := ProviderConfigs(ctx, broken); err == nil || !strings.Contains(err.Error(), "listing ProviderConfigList.kbridge.io: refused") {
		t.Errorf("ProviderConfigs() = %v", err)
	}
	malformed := object("kbridge.io/v1alpha1", "ProviderConfig", "", "bad", map[string]any{"spec": map[string]any{"provider": int64(3)}})
	if _, err := ProviderConfigs(ctx, cluster(t, false, malformed)); err == nil || !strings.Contains(err.Error(), "ProviderConfig bad") {
		t.Errorf("ProviderConfigs() = %v, want it to name the ProviderConfig", err)
	}
	if v := storedVersion(apiextv1.CustomResourceDefinition{}); v != "" {
		t.Errorf("storedVersion() = %q", v)
	}
}

func TestProviderConfigs(t *testing.T) {
	c := cluster(t, false,
		object("kbridge.io/v1alpha1", "ProviderConfig", "", "unifi-home", map[string]any{"spec": map[string]any{"provider": "unifi"}}),
		object("kbridge.io/v1alpha1", "ProviderConfig", "", "aws-prod", map[string]any{"spec": map[string]any{"provider": "aws"}}))
	configs, err := ProviderConfigs(context.Background(), c)
	if err != nil || len(configs) != 2 || configs[0].Object.GetName() != "aws-prod" || configs[1].Spec.Provider != "unifi" {
		t.Errorf("ProviderConfigs() = %+v, %v", configs, err)
	}
}

func TestConditions(t *testing.T) {
	u := unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"conditions": []any{
		"not a condition",
		map[string]any{"type": "Synced", "status": "False", "reason": "Drifted", "message": "m", "lastTransitionTime": "2026-01-02T03:04:05Z"},
	}}}}
	want := Condition{Type: "Synced", Status: "False", Reason: "Drifted", Message: "m", Transition: "2026-01-02T03:04:05Z"}
	got := Conditions(u)
	if !reflect.DeepEqual(got, []Condition{want}) || Find(got, "Synced") != want || Find(got, "Ready") != (Condition{}) {
		t.Errorf("Conditions() = %+v", got)
	}
}
