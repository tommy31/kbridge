package controller

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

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

// adoptionLookup runs the adopt lookup when the annotation asks for it and no object is known yet. It reports whether
// the lookup found nothing: the adopt annotation gives a way to look the object up without its identifier, and when
// that lookup finds nothing, an interrupted create left no object behind.
func (r *Reconciler) adoptionLookup(ctx context.Context, p *pass) (lookupEmpty bool, err error) {
	if _, asked := p.m.adoptFields(); !asked || p.call.Vars.ID != "" || p.obs.Exists {
		return false, nil
	}
	if err := r.adoptExisting(ctx, p); err != nil {
		return false, err
	}
	return p.call.Vars.ID == "", nil
}

// checkAdoptable refuses an adopt annotation that cannot identify an object of the spec: it names no field, the kind
// cannot list its objects, or it names a field that the spec does not set.
func checkAdoptable(key string, listable bool, fields []string, spec map[string]any) error {
	switch {
	case len(fields) == 0:
		return permanent(reasonAdoption, "%s names no field of spec.forProvider", api.AnnotationAdopt)
	case !listable:
		return permanent(reasonAdoption, "%s cannot list its external objects, so %s cannot find one; set %s to the identifier",
			key, api.AnnotationAdopt, api.AnnotationExternalName)
	}
	for _, f := range fields {
		if _, set := spec[f]; !set {
			return permanent(reasonAdoption, "%s names %q, which spec.forProvider does not set", api.AnnotationAdopt, f)
		}
	}
	return nil
}

// pickAdoptable returns the identifier of the one object that matches, or "" when none does. Several matches are
// refused, since kbridge would have to guess which one to adopt.
func pickAdoptable(ids, fields []string) (string, error) {
	switch len(ids) {
	case 0:
		return "", nil
	case 1:
		return ids[0], nil
	}
	return "", permanent(reasonAdoption, "%d external objects have the same %s (%s); set %s to the identifier of one",
		len(ids), strings.Join(fields, ", "), strings.Join(ids, ", "), api.AnnotationExternalName)
}

// findExisting returns the identifier of the only external object whose identity fields equal those of the spec,
// or "" when there is none. It refuses a guess: several such objects, or one that another resource manages, is an error.
func (r *Reconciler) findExisting(ctx context.Context, p *pass) (string, error) {
	fields, _ := p.m.adoptFields()
	if err := checkAdoptable(r.resource.Key(), r.resource.Spec.Discovery != nil, fields, p.call.Vars.Spec); err != nil {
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
	return pickAdoptable(ids, fields)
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

// matchStep is how an adoption lookup treats one listed object.
type matchStep string

const (
	// matchSkip rejects the object by its remembered reading, which is trusted for adoptionTTL.
	matchSkip matchStep = "Skip"
	// matchConfirm reads a remembered match again before it is taken.
	matchConfirm matchStep = "Confirm"
	// matchRead reads the object, since the index holds no fresh reading of it.
	matchRead matchStep = "Read"
)

// decideMatch chooses how a lookup treats a listed object. The rules, in order:
//   - a fresh reading that does not identify the spec is skipped, since a non-match is trusted for adoptionTTL;
//   - a fresh reading that identifies the spec is confirmed by a read, since the object may have changed since;
//   - any object without a fresh reading is read.
func decideMatch(fresh bool, rd reading, spec map[string]any, fields []string) matchStep {
	switch {
	case !fresh:
		return matchRead
	case rd.identifies(spec, fields):
		return matchConfirm
	}
	return matchSkip
}

// matchOne returns the identifier of a listed object whose identity fields equal those of the spec, or "" otherwise.
// A reading that the index holds is reused, and a match taken from it is confirmed by a read.
func (r *Reconciler) matchOne(ctx context.Context, lk *lookup, l engine.Listed) (string, error) {
	key := indexKey{providerConfig: lk.p.m.providerConfigRef(), id: l.ID}
	spec, now := lk.p.call.Vars.Spec, time.Now()
	rd, fresh := r.adoptions.get(key, now)
	switch decideMatch(fresh, rd, spec, lk.fields) {
	case matchSkip:
		return "", nil
	case matchConfirm:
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

// adopt only takes over an object this resource started creating, so that kbridge never deletes one it did not create.
func (r *Reconciler) adopt(ctx context.Context, m managed, call engine.Call) (string, error) {
	if !m.createPending() {
		return "", permanent("AlreadyExists",
			"an external object already exists for this spec; set the %s annotation to adopt it", api.AnnotationExternalName)
	}
	id, err := engine.ExternalName(ctx, call)
	if err != nil {
		return "", err
	}
	if err := r.annotate(ctx, m, map[string]*string{api.AnnotationExternalName: &id, api.AnnotationCreatePending: nil}); err != nil {
		return "", err
	}
	r.normalEvent(m.obj, "Adopted", "Adopt", fmt.Sprintf("adopted external object %s, which an interrupted create left", id))
	return id, nil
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

// claim is what a managed resource says about the external object it manages. spec is nil when it cannot be read.
type claim struct {
	key            types.NamespacedName
	providerConfig string
	externalName   string
	spec           map[string]any
}

// claimOf reads the claim of a managed resource. A forProvider that cannot be read leaves the spec nil.
func claimOf(m managed) claim {
	spec, _ := m.forProvider()
	return claim{key: m.key(), providerConfig: m.providerConfigRef(), externalName: m.externalName(), spec: spec}
}

// adoptionClaim is how another managed resource bears on the adoption of an external object.
type adoptionClaim string

const (
	// claimIgnored means the other resource is the same one, is in another ProviderConfig, or records no identifier.
	claimIgnored adoptionClaim = "Ignored"
	// claimTaken means the other resource manages an object that the adoption lookup must not read.
	claimTaken adoptionClaim = "Taken"
	// claimConflict means the other resource manages an object with the identity fields of the adopting one.
	claimConflict adoptionClaim = "Conflict"
)

// judgeClaim classifies the claim of another managed resource against the adopting one. The rules, in order:
//   - the resource itself, a resource in another ProviderConfig, and one that records no identifier are ignored;
//   - a resource whose spec has the identity fields of the adopting one is a conflict, since two resources must not manage one object;
//   - any other resource takes its object out of the lookup.
func judgeClaim(self, other claim, fields []string) adoptionClaim {
	switch {
	case other.key == self.key, other.externalName == "", other.providerConfig != self.providerConfig:
		return claimIgnored
	case other.spec != nil && sameFields(other.spec, self.spec, fields):
		return claimConflict
	}
	return claimTaken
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
	self := claim{key: m.key(), providerConfig: m.providerConfigRef(), externalName: m.externalName(), spec: spec}
	taken := map[string]bool{}
	for i := range list.Items {
		other := claimOf(managed{obj: &list.Items[i]})
		switch judgeClaim(self, other, fields) {
		case claimConflict:
			return nil, permanent(reasonAdoption, "external object %s is already managed by %s", other.externalName, other.key)
		case claimTaken:
			taken[other.externalName] = true
		}
	}
	return taken, nil
}
