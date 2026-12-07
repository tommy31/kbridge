package providertest

import (
	"context"
	"slices"
	"testing"

	"kbridge/internal/descriptor"
)

// TestShippedProviders runs the ResourceTest documents of the shipped descriptors.
func TestShippedProviders(t *testing.T) {
	set, err := descriptor.Load("../../providers", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range set.Resources {
		if !slices.ContainsFunc(set.Tests, func(rt *descriptor.ResourceTest) bool { return rt.Spec.Resource == r.Key() }) {
			t.Errorf("%s has no ResourceTest: add one under providers/%s/tests", r.Key(), r.Spec.Provider)
		}
	}
	results := Run(context.Background(), set, nil)
	for _, r := range results {
		t.Run(r.Resource+"/"+r.Case, func(t *testing.T) {
			if r.Err != nil {
				t.Error(r.Err)
			}
		})
	}
}
