// Package managedobj reads the kbridge fields of a managed resource: its ProviderConfig, external name, desired state and expression variables.
package managedobj

import (
	"errors"
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

// ProviderConfigRef returns the name of the ProviderConfig of a managed resource, or "" when unset.
func ProviderConfigRef(obj *unstructured.Unstructured) string {
	v, _, _ := unstructured.NestedString(obj.Object, "spec", "providerConfigRef")
	return v
}

// ExternalName returns the identifier of the external object that the resource recorded.
func ExternalName(obj *unstructured.Unstructured) string {
	return obj.GetAnnotations()[api.AnnotationExternalName]
}

// CreatePending reports whether a create started for the resource without its result being recorded.
func CreatePending(obj *unstructured.Unstructured) bool {
	_, ok := obj.GetAnnotations()[api.AnnotationCreatePending]
	return ok
}

// ForProvider returns the desired fields of the external object, which spec.forProvider holds.
func ForProvider(obj *unstructured.Unstructured) (map[string]any, error) {
	v, found, err := unstructured.NestedMap(obj.Object, "spec", "forProvider")
	if err != nil {
		return nil, fmt.Errorf("spec.forProvider: %w", err)
	}
	if !found {
		return nil, errors.New("spec.forProvider is missing")
	}
	return v, nil
}

// Vars builds the expression variables of a managed resource from its desired fields and the ProviderConfig values.
func Vars(obj *unstructured.Unstructured, spec map[string]any, config map[string]string) descriptor.Vars {
	return descriptor.Vars{
		Spec:   spec,
		Config: config,
		ID:     ExternalName(obj),
		Meta: map[string]any{
			"name": obj.GetName(), "namespace": obj.GetNamespace(), "uid": string(obj.GetUID()),
			"generation": obj.GetGeneration(), "labels": obj.GetLabels(), "annotations": obj.GetAnnotations(),
		},
	}
}
