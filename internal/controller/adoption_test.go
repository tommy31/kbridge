package controller

import (
	"fmt"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/envtesting"
)

// adoptionSpec builds the forProvider of a DNS record resource that adopts by name and type.
func adoptionSpec(name, content string) map[string]any {
	return map[string]any{"zoneId": dnsZone, "name": name, "type": "A", "content": content, "ttl": int64(300), "proxied": false}
}

// adoptingRecord builds a DNS record resource that carries the adopt annotation for the given fields.
func adoptingRecord(name string, forProvider map[string]any, fields string) *unstructured.Unstructured {
	obj := envtesting.ManagedObject(dnsGVK, name, "cloudflare", forProvider, nil)
	obj.SetAnnotations(map[string]string{api.AnnotationAdopt: fields})
	return obj
}

// TestAdoptionCostIsLinear adopts as many existing records as there are resources, and bounds the provider reads:
// each record is read once for the lookups of the kind, not once per lookup.
func TestAdoptionCostIsLinear(t *testing.T) {
	envtesting.RequireEnv(t)
	// Twelve records keep the wave well inside the wait of one resource at the rate limit of the test provider, and
	// still set the quadratic cost, about m*m/2 reads, apart from the bound.
	const m = 12
	seeded := map[string]string{}
	for i := range m {
		name := fmt.Sprintf("bulk-%02d.example.com", i)
		seeded[cloud.dns.seed(map[string]any{"name": name, "type": "A", "content": "192.0.2.50"})] = name
	}
	before, reads := cloud.dns.createCount(), cloud.dns.readCount()
	objs := make([]*unstructured.Unstructured, 0, m)
	for i := range m {
		name := fmt.Sprintf("bulk-%02d.example.com", i)
		obj := adoptingRecord(fmt.Sprintf("bulk-%02d", i), adoptionSpec(name, "192.0.2.51"), "name,type")
		envtesting.Create(t, obj)
		objs = append(objs, obj)
	}
	adopted := map[string]string{}
	for _, obj := range objs {
		waitSynced(t, obj)
		id := envtesting.Fetch(t, obj).GetAnnotations()[api.AnnotationExternalName]
		if _, dup := adopted[id]; dup || seeded[id] != obj.GetName()+".example.com" {
			t.Fatalf("%s adopted %q, which is not its own record, or a record taken twice", obj.GetName(), id)
		}
		adopted[id] = obj.GetName()
	}
	if n := cloud.dns.createCount() - before; n != 0 {
		t.Fatalf("%d create requests; the adoptions must not create", n)
	}
	n, limit := cloud.dns.readCount()-reads, 6*m
	t.Logf("%d provider reads to adopt %d records", n, m)
	if n > limit {
		t.Fatalf("%d provider reads to adopt %d records, want at most %d", n, m, limit)
	}
	for _, obj := range objs {
		envtesting.DeleteAndWait(t, obj)
	}
}

// TestAdoptionConfirmsRememberedMatch checks that a record remembered as a match is not adopted once it no longer
// matches: the lookup reads it again before it takes it over.
func TestAdoptionConfirmsRememberedMatch(t *testing.T) {
	envtesting.RequireEnv(t)
	first := cloud.dns.seed(map[string]any{"name": "twice.example.com", "type": "A", "content": "192.0.2.60"})
	second := cloud.dns.seed(map[string]any{"name": "twice.example.com", "type": "A", "content": "192.0.2.61"})
	twice := adoptingRecord("twice", adoptionSpec("twice.example.com", "192.0.2.62"), "name,type")
	envtesting.Create(t, twice)
	waitCondition(t, twice, "False", "AdoptionError")

	// The first record is renamed outside kbridge and the second one is deleted: a lookup that trusted its memory
	// would adopt the renamed record.
	cloud.dns.remove(second)
	cloud.dns.mutate(first, func(rec map[string]any) { rec["name"] = "moved.example.com" })
	before := cloud.dns.createCount()
	poke(t, twice)
	waitSynced(t, twice)
	if id := envtesting.Fetch(t, twice).GetAnnotations()[api.AnnotationExternalName]; id == first {
		t.Fatal("the renamed record was adopted although it no longer matches")
	}
	if n := cloud.dns.createCount() - before; n != 1 {
		t.Fatalf("%d create requests, want 1 for the record that no longer exists", n)
	}
	envtesting.DeleteAndWait(t, twice)
}

// TestAdoptionFindsNewRecord checks that a record created after the lookups of the kind have read the others is
// found by a later lookup, because each lookup lists the objects afresh.
func TestAdoptionFindsNewRecord(t *testing.T) {
	envtesting.RequireEnv(t)
	other := adoptingRecord("unrelated", adoptionSpec("unrelated.example.com", "192.0.2.70"), "name,type")
	envtesting.Create(t, other)
	waitSynced(t, other)
	late := cloud.dns.seed(map[string]any{"name": "late.example.com", "type": "A", "content": "192.0.2.71"})
	before := cloud.dns.createCount()
	found := adoptingRecord("late", adoptionSpec("late.example.com", "192.0.2.71"), "name,type")
	envtesting.Create(t, found)
	waitSynced(t, found)
	if id := envtesting.Fetch(t, found).GetAnnotations()[api.AnnotationExternalName]; id != late {
		t.Fatalf("external name %q, want the record created after the first lookup %s", id, late)
	}
	if n := cloud.dns.createCount() - before; n != 0 {
		t.Fatalf("%d create requests; the record existed and must be adopted", n)
	}
	envtesting.DeleteAndWait(t, found)
	envtesting.DeleteAndWait(t, other)
}

// TestAdoptionReadFailureStopsLookup checks that a record whose read fails stops the lookup, is not remembered as
// absent, and is adopted once its read succeeds.
func TestAdoptionReadFailureStopsLookup(t *testing.T) {
	envtesting.RequireEnv(t)
	id := cloud.dns.seed(map[string]any{"name": "unread.example.com", "type": "A", "content": "192.0.2.80"})
	cloud.dns.failReads(id, true)
	before := cloud.dns.createCount()
	unread := adoptingRecord("unread", adoptionSpec("unread.example.com", "192.0.2.81"), "name,type")
	envtesting.Create(t, unread)
	waitCondition(t, unread, "False", "APIError")
	if n := cloud.dns.createCount() - before; n != 0 {
		t.Fatalf("%d create requests while the record cannot be read; creating could duplicate it", n)
	}
	cloud.dns.failReads(id, false)
	waitSynced(t, unread)
	if got := envtesting.Fetch(t, unread).GetAnnotations()[api.AnnotationExternalName]; got != id {
		t.Fatalf("external name %q, want the record %s", got, id)
	}
	if n := cloud.dns.createCount() - before; n != 0 {
		t.Fatalf("%d create requests after the read succeeded, want 0", n)
	}
	envtesting.DeleteAndWait(t, unread)
}
