package managedobj

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
)

// managed returns a managed resource with the given spec and annotations.
func managed(spec map[string]any, annotations map[string]string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	obj.SetName("bucket")
	obj.SetNamespace("web")
	obj.SetAnnotations(annotations)
	return obj
}

func TestProviderConfigRef(t *testing.T) {
	if got := ProviderConfigRef(managed(map[string]any{"providerConfigRef": "aws"}, nil)); got != "aws" {
		t.Fatalf("ProviderConfigRef() = %q, want aws", got)
	}
	if got := ProviderConfigRef(managed(map[string]any{}, nil)); got != "" {
		t.Fatalf("ProviderConfigRef() = %q, want empty", got)
	}
}

func TestAnnotationReaders(t *testing.T) {
	obj := managed(nil, map[string]string{api.AnnotationExternalName: "id-1", api.AnnotationCreatePending: "now"})
	if got := ExternalName(obj); got != "id-1" {
		t.Fatalf("ExternalName() = %q, want id-1", got)
	}
	if !CreatePending(obj) || CreatePending(managed(nil, nil)) {
		t.Fatal("CreatePending() does not follow the annotation")
	}
}

func TestForProvider(t *testing.T) {
	fp, err := ForProvider(managed(map[string]any{"forProvider": map[string]any{"name": "x"}}, nil))
	if err != nil || fp["name"] != "x" {
		t.Fatalf("ForProvider() = %v, %v", fp, err)
	}
	if _, err := ForProvider(managed(map[string]any{}, nil)); err == nil {
		t.Fatal("ForProvider() accepted a resource without spec.forProvider")
	}
	if _, err := ForProvider(managed(map[string]any{"forProvider": "text"}, nil)); err == nil {
		t.Fatal("ForProvider() accepted spec.forProvider that is not an object")
	}
}

func TestVars(t *testing.T) {
	obj := managed(nil, map[string]string{api.AnnotationExternalName: "id-1"})
	v := Vars(obj, map[string]any{"size": 2}, map[string]string{"account": "a"})
	if v.ID != "id-1" || v.Config["account"] != "a" || v.Spec["size"] != 2 {
		t.Fatalf("Vars() = %+v", v)
	}
	if v.Meta["name"] != "bucket" || v.Meta["namespace"] != "web" {
		t.Fatalf("Vars().Meta = %v", v.Meta)
	}
}
