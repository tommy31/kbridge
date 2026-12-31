package controller

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/engine"
)

// adoptionTTL bounds how long a reading of an external object serves the adoption lookups of its kind. Five minutes
// lets the resources that adopt in one wave share their readings, which the provider rate limit spreads over minutes,
// and it bounds how late an identity change of an unmanaged object reaches a lookup that trusts a non-match.
const adoptionTTL = 5 * time.Minute

// indexKey identifies an external object in the adoption index: its ProviderConfig and its external identifier.
type indexKey struct {
	providerConfig string
	id             string
}

// reading is the outcome of describing one listed object. keep is false for an object that is not describable.
type reading struct {
	found engine.Discovered
	keep  bool
}

// identifies reports whether the reading describes an object whose identity fields equal those of the spec.
func (rd reading) identifies(spec map[string]any, fields []string) bool {
	return rd.keep && sameFields(rd.found.ForProvider, spec, fields)
}

// indexEntry is a reading with the time it was taken.
type indexEntry struct {
	reading
	readAt time.Time
}

// adoptionIndex holds the readings that the adoption lookups of one kind took from the provider, so that a lookup
// reads each external object once per adoptionTTL instead of once per lookup. Its zero value is ready to use.
type adoptionIndex struct {
	// mu guards entries and lookups, which the workers of the kind share.
	mu      sync.Mutex
	entries map[indexKey]indexEntry
	// lookups holds one lock for each ProviderConfig, see lookupLock.
	lookups map[string]*sync.Mutex
}

// lookupLock returns the lock that serialises the lookups of one ProviderConfig. A lookup holds it across its provider
// calls: the provider limits the requests of a ProviderConfig, and a lookup that waits then finds the readings of the
// one before it. The lookups of another ProviderConfig do not wait for it. A waiting lookup does not see its context
// end, but each provider request is bounded by the request timeout.
func (a *adoptionIndex) lookupLock(providerConfig string) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lookups == nil {
		a.lookups = map[string]*sync.Mutex{}
	}
	lock, ok := a.lookups[providerConfig]
	if !ok {
		lock = &sync.Mutex{}
		a.lookups[providerConfig] = lock
	}
	return lock
}

// get returns the reading of an object when it was taken less than adoptionTTL before now.
func (a *adoptionIndex) get(key indexKey, now time.Time) (reading, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.entries[key]
	if !ok || now.Sub(e.readAt) >= adoptionTTL {
		return reading{}, false
	}
	return e.reading, true
}

// put stores the reading of an object taken at now.
func (a *adoptionIndex) put(key indexKey, rd reading, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.entries == nil {
		a.entries = map[indexKey]indexEntry{}
	}
	a.entries[key] = indexEntry{reading: rd, readAt: now}
}

// forget drops the reading of an object.
func (a *adoptionIndex) forget(key indexKey) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.entries, key)
}

// prune drops the readings of a ProviderConfig whose identifiers a complete listing no longer returns, so that the
// index holds only the objects that exist.
func (a *adoptionIndex) prune(providerConfig string, listed []engine.Listed) {
	a.mu.Lock()
	defer a.mu.Unlock()
	present := make(map[string]bool, len(listed))
	for _, l := range listed {
		present[l.ID] = true
	}
	for key := range a.entries {
		if key.providerConfig == providerConfig && !present[key.id] {
			delete(a.entries, key)
		}
	}
}

// lookup is one adoption lookup: the pass of the resource that adopts, the identity fields it matches on, and the
// external objects that other resources of the same ProviderConfig manage.
type lookup struct {
	p      *pass
	fields []string
	taken  map[string]bool
}

// checkAdoptable refuses an adopt annotation that cannot identify an object of the spec.
func (r *Reconciler) checkAdoptable(p *pass, fields []string) error {
	switch {
	case len(fields) == 0:
		return permanent(reasonAdoption, "%s names no field of spec.forProvider", api.AnnotationAdopt)
	case r.resource.Spec.Discovery == nil:
		return permanent(reasonAdoption, "%s cannot list its external objects, so %s cannot find one; set %s to the identifier",
			r.resource.Key(), api.AnnotationAdopt, api.AnnotationExternalName)
	}
	for _, f := range fields {
		if _, set := p.call.Vars.Spec[f]; !set {
			return permanent(reasonAdoption, "%s names %q, which spec.forProvider does not set", api.AnnotationAdopt, f)
		}
	}
	return nil
}

// findExisting returns the identifier of the only external object whose identity fields equal those of the spec,
// or "" when there is none. It refuses a guess: several such objects, or one that another resource manages, is an error.
func (r *Reconciler) findExisting(ctx context.Context, p *pass) (string, error) {
	fields, _ := p.m.adoptFields()
	if err := r.checkAdoptable(p, fields); err != nil {
		return "", err
	}
	taken, err := r.managedElsewhere(ctx, p.m, fields)
	if err != nil {
		return "", err
	}
	lock := r.adoptions.lookupLock(p.m.providerConfigRef())
	lock.Lock()
	defer lock.Unlock()
	listed, err := r.engine.List(ctx, p.call)
	if err != nil {
		return "", fmt.Errorf("listing the objects to adopt: %w", err)
	}
	ids, err := r.matchListed(ctx, &lookup{p: p, fields: fields, taken: taken}, listed)
	if err != nil {
		return "", err
	}
	switch len(ids) {
	case 0:
		return "", nil
	case 1:
		return ids[0], nil
	}
	return "", permanent(reasonAdoption, "%d external objects have the same %s (%s); set %s to the identifier of one",
		len(ids), strings.Join(fields, ", "), strings.Join(ids, ", "), api.AnnotationExternalName)
}

// matchListed returns the identifiers of the listed objects that match the spec. A listing that fails stops the lookup,
// since an object that cannot be listed may be the one to adopt. An object that another resource manages is skipped unread.
func (r *Reconciler) matchListed(ctx context.Context, lk *lookup, listed []engine.Listed) ([]string, error) {
	var ids []string
	for _, l := range listed {
		if l.Err != nil {
			return nil, fmt.Errorf("listing the objects to adopt: %w", l.Err)
		}
		if lk.taken[l.ID] {
			continue
		}
		id, err := r.matchOne(ctx, lk, l)
		if err != nil {
			return nil, err
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	// Only a complete listing tells which objects are gone, so the index is pruned after it.
	r.adoptions.prune(lk.p.m.providerConfigRef(), listed)
	return ids, nil
}

// matchOne returns the identifier of a listed object whose identity fields equal those of the spec, or "" otherwise.
// A reading that the index holds is reused, and a match taken from it is confirmed by a read.
func (r *Reconciler) matchOne(ctx context.Context, lk *lookup, l engine.Listed) (string, error) {
	key := indexKey{providerConfig: lk.p.m.providerConfigRef(), id: l.ID}
	spec, now := lk.p.call.Vars.Spec, time.Now()
	rd, fresh := r.adoptions.get(key, now)
	switch {
	case fresh && !rd.identifies(spec, lk.fields):
		// A remembered non-match is trusted until adoptionTTL. The identity fields of an unmanaged object that change
		// outside kbridge within that window are seen late, a window that already existed between the lookup and the create.
		return "", nil
	case fresh:
		// The object may have changed since it was read, so a remembered match is read again before it is taken.
		confirmed, err := r.read(ctx, lk.p.call, l)
		if err != nil {
			return "", err
		}
		if confirmed.identifies(spec, lk.fields) {
			return confirmed.found.ID, nil
		}
		r.adoptions.forget(key)
		return "", nil
	}
	rd, err := r.read(ctx, lk.p.call, l)
	if err != nil {
		return "", err
	}
	r.adoptions.put(key, rd, now)
	if rd.identifies(spec, lk.fields) {
		return rd.found.ID, nil
	}
	return "", nil
}

// read describes one listed object with a read of the provider. A failed read stops the lookup, since the object may be
// the one to adopt: creating another could duplicate it.
func (r *Reconciler) read(ctx context.Context, c engine.Call, l engine.Listed) (reading, error) {
	found, keep := r.engine.Describe(ctx, c, l)
	if keep && found.Err != nil {
		return reading{}, fmt.Errorf("listing the objects to adopt: %w", found.Err)
	}
	return reading{found: found, keep: keep}, nil
}

// adoptExisting takes over the one external object that the adopt annotation identifies, and leaves the pass as if
// the resource had always named it. Without such an object, the pass goes on and creates one.
func (r *Reconciler) adoptExisting(ctx context.Context, p *pass) error {
	id, err := r.findExisting(ctx, p)
	if err != nil || id == "" {
		return err
	}
	if err := r.annotate(ctx, p.m, map[string]*string{api.AnnotationExternalName: &id, api.AnnotationCreatePending: nil}); err != nil {
		return fmt.Errorf("record external name %q: %w", id, err)
	}
	r.normalEvent(p.m.obj, "Adopted", "Adopt", fmt.Sprintf("adopted external object %s, which %s identifies", id, api.AnnotationAdopt))
	p.call.Vars.ID = id
	p.obs, err = r.engine.Read(ctx, p.call)
	return err
}

// sameFields reports whether two forProvider maps agree on every listed field.
func sameFields(a, b map[string]any, fields []string) bool {
	for _, f := range fields {
		if x, ok := a[f]; !ok || !engine.Equal(x, b[f]) {
			return false
		}
	}
	return true
}

// managedElsewhere returns the external objects that the other resources of the same ProviderConfig manage.
// It refuses the adoption when one of them manages an object with the same identity fields as this resource.
func (r *Reconciler) managedElsewhere(ctx context.Context, m managed, fields []string) (map[string]bool, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(r.gvk.GroupVersion().WithKind(r.gvk.Kind + "List"))
	if err := r.listManaged(ctx, list); err != nil {
		return nil, fmt.Errorf("listing the resources that manage the objects to adopt: %w", err)
	}
	spec, err := m.forProvider()
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for i := range list.Items {
		other := managed{obj: &list.Items[i]}
		id := other.externalName()
		if other.key() == m.key() || id == "" || other.providerConfigRef() != m.providerConfigRef() {
			continue
		}
		// A spec that cannot be read identifies nothing, so it cannot claim the same object.
		if theirs, err := other.forProvider(); err == nil && sameFields(theirs, spec, fields) {
			return nil, permanent(reasonAdoption, "external object %s is already managed by %s", id, other.key())
		}
		taken[id] = true
	}
	return taken, nil
}
