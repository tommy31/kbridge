package ui

import (
	"maps"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/inventory"
)

func TestCategories(t *testing.T) {
	config := func(provider, category string) inventory.ProviderConfig {
		pc := inventory.ProviderConfig{Object: unstructured.Unstructured{Object: map[string]any{}}, Spec: api.ProviderConfigSpec{Provider: provider}}
		if category != "" {
			pc.Object.SetAnnotations(map[string]string{api.AnnotationCategory: category})
		}
		return pc
	}
	kinds := []inventory.Kind{{Provider: "proxmox"}, {Provider: "aws"}, {Provider: "mine"}, {Provider: "plain"}}
	got := categories(kinds, []inventory.ProviderConfig{
		config("aws", ""), config("aws", "storage"), config("mine", "Printing"), config("theirs", "printing"), config("hidden", "other"),
	})
	filled := map[string][]string{}
	names := make([]string, 0, len(got))
	for _, c := range got {
		names = append(names, c.Name)
		if len(c.Providers) > 0 {
			filled[c.Name] = c.Providers
		}
	}
	want := map[string][]string{"Hypervisors": {"proxmox"}, "Storage": {"aws"}, "Printing": {"mine", "theirs"}, "Other": {"hidden", "plain"}}
	if !maps.EqualFunc(filled, want, slices.Equal) {
		t.Errorf("categories = %v, want %v", filled, want)
	}
	if n := len(names); names[0] != "Hypervisors" || names[n-2] != "Printing" || names[n-1] != otherCategory {
		t.Errorf("order = %v", names)
	}
}

// Each provider has one category.
func TestKnownCategoriesAreDistinct(t *testing.T) {
	seen := map[string]string{}
	for _, c := range knownCategories {
		for _, p := range c.Providers {
			if seen[p] != "" {
				t.Errorf("%s is in %s and in %s", p, seen[p], c.Name)
			}
			seen[p] = c.Name
		}
	}
}
