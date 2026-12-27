// Package inventory reads what kbridge manages in a cluster, for the commands that show it.
// It finds the kinds by the label of their CRDs, so it needs no descriptor, and it never reads a Secret.
package inventory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
)

// LabelProvider marks the CRD of a managed resource kind with its provider; the ProviderConfig CRD has none.
const LabelProvider = "kbridge.io/provider"

// Kind is one kind of managed resource that the cluster serves.
type Kind struct {
	Provider string
	// GVK holds the version that the API server stores.
	GVK      schema.GroupVersionKind
	listKind string
}

// Kinds lists the kinds whose CRD kbridge generated, sorted by provider, kind and group.
func Kinds(ctx context.Context, c client.Reader) ([]Kind, error) {
	var crds apiextv1.CustomResourceDefinitionList
	if err := c.List(ctx, &crds, client.HasLabels{LabelProvider}); err != nil {
		return nil, fmt.Errorf("listing the kbridge CRDs: %w", err)
	}
	if len(crds.Items) == 0 {
		return nil, errors.New("no kbridge CRD in the cluster: is kbridge installed, and is this the right context?")
	}
	kinds := make([]Kind, 0, len(crds.Items))
	for _, crd := range crds.Items {
		kinds = append(kinds, Kind{
			Provider: crd.Labels[LabelProvider],
			GVK:      schema.GroupVersionKind{Group: crd.Spec.Group, Version: storedVersion(crd), Kind: crd.Spec.Names.Kind},
			listKind: crd.Spec.Names.ListKind,
		})
	}
	slices.SortFunc(kinds, func(a, b Kind) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.GVK.Kind, b.GVK.Kind), cmp.Compare(a.GVK.Group, b.GVK.Group))
	})
	return kinds, nil
}

// storedVersion returns the version of a CRD that the API server stores.
func storedVersion(crd apiextv1.CustomResourceDefinition) string {
	for _, v := range crd.Spec.Versions {
		if v.Storage {
			return v.Name
		}
	}
	return ""
}

// Resources lists the managed resources of one kind, in one namespace or, when it is empty, in all.
func Resources(ctx context.Context, c client.Reader, k Kind, namespace string) ([]unstructured.Unstructured, error) {
	gvk := k.GVK
	gvk.Kind = k.listKind
	return list(ctx, c, gvk, namespace)
}

// list returns the objects of a list kind.
func list(ctx context.Context, c client.Reader, gvk schema.GroupVersionKind, namespace string) ([]unstructured.Unstructured, error) {
	var l unstructured.UnstructuredList
	l.SetGroupVersionKind(gvk)
	if err := c.List(ctx, &l, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("listing %s.%s: %w", gvk.Kind, gvk.Group, err)
	}
	return l.Items, nil
}

// ProviderConfig is one ProviderConfig of the cluster, with its decoded spec.
type ProviderConfig struct {
	Object unstructured.Unstructured
	Spec   api.ProviderConfigSpec
}

// ProviderConfigs lists the ProviderConfigs, sorted by name.
func ProviderConfigs(ctx context.Context, c client.Reader) ([]ProviderConfig, error) {
	gvk := api.ProviderConfigGVK
	gvk.Kind += "List"
	items, err := list(ctx, c, gvk, "")
	if err != nil {
		return nil, err
	}
	out := make([]ProviderConfig, 0, len(items))
	for _, item := range items {
		pc := ProviderConfig{Object: item}
		raw, _, _ := unstructured.NestedMap(item.Object, "spec")
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &pc.Spec); err != nil {
			return nil, fmt.Errorf("ProviderConfig %s: %w", item.GetName(), err)
		}
		out = append(out, pc)
	}
	slices.SortFunc(out, func(a, b ProviderConfig) int { return cmp.Compare(a.Object.GetName(), b.Object.GetName()) })
	return out, nil
}

// Condition is one status condition of an object.
type Condition struct {
	Type       string `json:"type"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Message    string `json:"message,omitempty"`
	Transition string `json:"lastTransitionTime,omitempty"`
}

// Conditions reads the status conditions of an object and skips the malformed ones.
func Conditions(u unstructured.Unstructured) []Condition {
	raw, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
	var out []Condition
	for _, r := range raw {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		var c Condition
		c.Type, _ = m["type"].(string)
		c.Status, _ = m["status"].(string)
		c.Reason, _ = m["reason"].(string)
		c.Message, _ = m["message"].(string)
		c.Transition, _ = m["lastTransitionTime"].(string)
		out = append(out, c)
	}
	return out
}

// Find returns the condition of the given type, or a zero one.
func Find(conditions []Condition, kind string) Condition {
	for _, c := range conditions {
		if c.Type == kind {
			return c
		}
	}
	return Condition{}
}
