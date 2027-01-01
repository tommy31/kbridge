package controller

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"kbridge/internal/engine"
)

// readingOf builds a reading of a describable object with the given identity field.
func readingOf(id, name string) reading {
	return reading{found: engine.Discovered{ID: id, ForProvider: map[string]any{"name": name}}, keep: true}
}

// TestAdoptionIndexExpiry checks that a reading serves lookups until adoptionTTL after it was taken, and no later.
func TestAdoptionIndexExpiry(t *testing.T) {
	var a adoptionIndex
	key := indexKey{providerConfig: "cloudflare", id: "a"}
	taken := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a.put(key, readingOf("a", "one"), taken)
	if _, ok := a.get(key, taken.Add(adoptionTTL-time.Second)); !ok {
		t.Fatal("the reading expired before adoptionTTL")
	}
	if _, ok := a.get(key, taken.Add(adoptionTTL)); ok {
		t.Fatal("the reading served a lookup at adoptionTTL")
	}
	if _, ok := a.get(indexKey{providerConfig: "other", id: "a"}, taken); ok {
		t.Fatal("a reading of one ProviderConfig served another")
	}
}

// TestAdoptionIndexForget checks that a forgotten reading is no longer served.
func TestAdoptionIndexForget(t *testing.T) {
	var a adoptionIndex
	key := indexKey{providerConfig: "cloudflare", id: "a"}
	now := time.Now()
	a.put(key, readingOf("a", "one"), now)
	a.forget(key)
	if _, ok := a.get(key, now); ok {
		t.Fatal("a forgotten reading was served")
	}
}

// TestAdoptionIndexPrune checks that a complete listing drops the readings of its ProviderConfig that it no longer
// returns, and keeps those of the other ProviderConfigs.
func TestAdoptionIndexPrune(t *testing.T) {
	var a adoptionIndex
	now := time.Now()
	a.put(indexKey{providerConfig: "cloudflare", id: "a"}, readingOf("a", "one"), now)
	a.put(indexKey{providerConfig: "cloudflare", id: "gone"}, readingOf("gone", "two"), now)
	a.put(indexKey{providerConfig: "other", id: "gone"}, readingOf("gone", "three"), now)
	a.prune("cloudflare", []engine.Listed{{ID: "a"}})
	if _, ok := a.get(indexKey{providerConfig: "cloudflare", id: "gone"}, now); ok {
		t.Fatal("a reading of an object that the listing no longer returns was kept")
	}
	if _, ok := a.get(indexKey{providerConfig: "cloudflare", id: "a"}, now); !ok {
		t.Fatal("a reading of a listed object was dropped")
	}
	if _, ok := a.get(indexKey{providerConfig: "other", id: "gone"}, now); !ok {
		t.Fatal("a reading of another ProviderConfig was dropped")
	}
}

// TestAdoptionIndexNotDescribable checks that an object that is not describable is remembered as such, and that
// the identity fields of a reading match only when the object is describable.
func TestAdoptionIndexNotDescribable(t *testing.T) {
	var a adoptionIndex
	key := indexKey{providerConfig: "cloudflare", id: "skipped"}
	now := time.Now()
	a.put(key, reading{found: engine.Discovered{ID: "skipped"}, keep: false}, now)
	rd, ok := a.get(key, now)
	if !ok || rd.keep {
		t.Fatalf("get() = %+v, %v, want the remembered absence", rd, ok)
	}
	spec := map[string]any{"name": "one"}
	if rd.identifies(spec, []string{"name"}) {
		t.Fatal("a reading that is not describable identifies an object")
	}
	if !readingOf("a", "one").identifies(spec, []string{"name"}) {
		t.Fatal("a describable reading with the same identity fields does not identify the object")
	}
	if readingOf("a", "two").identifies(spec, []string{"name"}) {
		t.Fatal("a reading with other identity fields identifies the object")
	}
}

// TestAdoptionIndexLookupLockIsPerProviderConfig checks that the lookups of one ProviderConfig share a lock and that
// another ProviderConfig does not wait for it.
func TestAdoptionIndexLookupLockIsPerProviderConfig(t *testing.T) {
	t.Parallel()
	var a adoptionIndex
	home := a.lookupLock("home")
	if a.lookupLock("home") != home {
		t.Fatal("two lookups of one ProviderConfig got different locks")
	}
	home.Lock()
	defer home.Unlock()
	if !a.lookupLock("office").TryLock() {
		t.Fatal("a lookup of another ProviderConfig waits for the lock of the first")
	}
}

// TestAdoptionIndexConcurrent checks that the workers of one kind can use the index at the same time.
func TestAdoptionIndexConcurrent(t *testing.T) {
	t.Parallel()
	var a adoptionIndex
	now := time.Now()
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				key := indexKey{providerConfig: "cloudflare", id: fmt.Sprint(i % 20)}
				a.put(key, readingOf(key.id, "one"), now)
				a.get(key, now)
				if i%50 == w {
					a.forget(key)
				}
				if i%70 == 0 {
					a.prune("cloudflare", []engine.Listed{{ID: "1"}, {ID: "2"}})
				}
			}
		}()
	}
	wg.Wait()
}
