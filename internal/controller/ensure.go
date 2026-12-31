package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// ensure makes the external object exist; proceed is false when the drift policy leaves it deleted.
func (r *Reconciler) ensure(ctx context.Context, p *pass) (proceed bool, err error) {
	// The adopt annotation gives a way to look the object up without its identifier: when that lookup finds
	// nothing, an interrupted create left no object behind.
	absent := false
	if _, asked := p.m.adoptFields(); asked && p.call.Vars.ID == "" && !p.obs.Exists {
		if err = r.adoptExisting(ctx, p); err != nil {
			return false, err
		}
		absent = p.call.Vars.ID == ""
	}
	id, exists := p.call.Vars.ID, p.obs.Exists
	switch {
	case exists && id == "":
		if p.call.Vars.ID, err = r.adopt(ctx, p.m, p.call); err != nil {
			return false, err
		}
	case !exists && id == "" && p.m.createPending() && r.resource.ReadNeedsID() && !p.st.createRejected() && !absent:
		if err = r.resumeCreate(ctx, p); err != nil {
			return false, err
		}
		// The create or the next update sends the current values.
		p.st.rotated = nil
	case !exists && id != "" && p.st.ObservedGeneration == 0:
		// The object was created but never synced: an eventually consistent API may not show it yet.
		return false, notVisible(id)
	case !exists && id != "":
		if !r.recreateAfterExternalDeletion(ctx, p) {
			return false, nil
		}
		fallthrough
	case !exists:
		if err = r.createAndRead(ctx, p); err != nil {
			return false, err
		}
		// The create sent the current values.
		p.st.rotated = nil
	}
	return true, nil
}

// observe reports absent, without any call, an object whose lookup needs a name it does not have yet.
func (r *Reconciler) observe(ctx context.Context, call engine.Call) (engine.Observation, error) {
	if call.Vars.ID == "" && r.resource.ReadNeedsID() {
		return engine.Observation{}, nil
	}
	return r.engine.Read(ctx, call)
}

// resumeCreate goes on after an interrupted create when the spec alone gives the name of the object: it takes the
// object over if the create made it, and creates it otherwise. A name that only the provider assigns stops the sync,
// since creating again could duplicate an object whose create response was lost.
func (r *Reconciler) resumeCreate(ctx context.Context, p *pass) error {
	id, err := engine.ExternalName(ctx, p.call)
	if err != nil {
		return permanent(reasonCreatePending,
			"a previous create may have succeeded, and the object cannot be looked up without its identifier; "+
				"set %s to its identifier, or remove %s to create it again", api.AnnotationExternalName, api.AnnotationCreatePending)
	}
	p.call.Vars.ID = id
	if p.obs, err = r.engine.Read(ctx, p.call); err != nil {
		return err
	}
	if !p.obs.Exists {
		p.call.Vars.ID = ""
		return r.createAndRead(ctx, p)
	}
	if err := r.annotate(ctx, p.m, map[string]*string{api.AnnotationExternalName: &id, api.AnnotationCreatePending: nil}); err != nil {
		return fmt.Errorf("record external name %q: %w", id, err)
	}
	r.normalEvent(p.m.obj, "Adopted", "Adopt", fmt.Sprintf("adopted external object %s, which an interrupted create left", id))
	return nil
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

// findExisting returns the identifier of the only external object whose identity fields equal those of the spec,
// or "" when there is none. It refuses a guess: several such objects, or one that another resource manages, is an error.
func (r *Reconciler) findExisting(ctx context.Context, p *pass) (string, error) {
	fields, _ := p.m.adoptFields()
	switch {
	case len(fields) == 0:
		return "", permanent(reasonAdoption, "%s names no field of spec.forProvider", api.AnnotationAdopt)
	case r.resource.Spec.Discovery == nil:
		return "", permanent(reasonAdoption, "%s cannot list its external objects, so %s cannot find one; set %s to the identifier",
			r.resource.Key(), api.AnnotationAdopt, api.AnnotationExternalName)
	}
	for _, f := range fields {
		if _, set := p.call.Vars.Spec[f]; !set {
			return "", permanent(reasonAdoption, "%s names %q, which spec.forProvider does not set", api.AnnotationAdopt, f)
		}
	}
	taken, err := r.managedElsewhere(ctx, p.m, fields)
	if err != nil {
		return "", err
	}
	listed, err := r.engine.List(ctx, p.call)
	if err != nil {
		return "", fmt.Errorf("listing the objects to adopt: %w", err)
	}
	var ids []string
	for _, l := range listed {
		if l.Err != nil {
			// An object that cannot be listed may be the one to adopt: creating another could duplicate it.
			return "", fmt.Errorf("listing the objects to adopt: %w", l.Err)
		}
		// An object that another resource manages is not up for adoption, and reading it would cost one call for each.
		if taken[l.ID] {
			continue
		}
		d, keep := r.engine.Describe(ctx, p.call, l)
		switch {
		case !keep:
			continue
		case d.Err != nil:
			// An object that cannot be read may be the one to adopt: creating another could duplicate it.
			return "", fmt.Errorf("listing the objects to adopt: %w", d.Err)
		}
		if sameFields(d.ForProvider, p.call.Vars.Spec, fields) {
			ids = append(ids, d.ID)
		}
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

// notVisible reports an object that exists but that the API does not show.
func notVisible(id string) error {
	return fmt.Errorf("external object %q not found; it may not be visible yet", id)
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

// recreateAfterExternalDeletion reports the deletion and tells whether the policy asks to recreate the object.
func (r *Reconciler) recreateAfterExternalDeletion(ctx context.Context, p *pass) bool {
	r.reportDrift(ctx, p.m, driftReport{policy: p.policy, reason: "ExternallyDeleted"})
	// The observed state describes a deleted object; a recreate in the same sync restores it before dependents see a gap.
	p.st.AtProvider = nil
	p.st.set(condReady, false, "ExternallyDeleted", "the external object was deleted outside kbridge")
	if p.policy == descriptor.DriftReapply {
		return true
	}
	p.st.set(condSynced, p.policy == descriptor.DriftIgnore, "ExternallyDeleted", "drift policy "+string(p.policy)+" leaves it deleted")
	r.drift.mark(r.gvk.GroupKind(), p.m.key(), p.policy == descriptor.DriftAlert)
	return false
}

// createAndRead creates the external object and reads it back.
func (r *Reconciler) createAndRead(ctx context.Context, p *pass) error {
	if p.st.createRejected() {
		// The refusal of the last create is forgotten before the next one is sent: a crash during this create
		// must leave it pending, not refused.
		p.st.set(condSynced, false, reasonCreatePending, "creating the external object again after the provider refused it")
		if err := r.writeStatus(ctx, p.m, *p.st); err != nil {
			return err
		}
	}
	id, err := r.create(ctx, p.m, p.call)
	if err != nil {
		return err
	}
	// The new object starts unsynced, so that an API slow to show it is not taken for another external deletion.
	// Only an accepted create resets it: after a rejected one, the next sync must create the object again.
	p.st.ObservedGeneration = 0
	p.call.Vars.ID = id
	if p.obs, err = r.engine.Read(ctx, p.call); err == nil && !p.obs.Exists {
		err = notVisible(id)
	}
	return err
}

// create keeps the pending mark on failure, so that a later read that finds the object knows this resource made it.
func (r *Reconciler) create(ctx context.Context, m managed, call engine.Call) (string, error) {
	// The mark is written once, because each change of it triggers a reconcile.
	if !m.createPending() {
		now := time.Now().UTC().Format(time.RFC3339)
		if err := r.annotate(ctx, m, map[string]*string{api.AnnotationCreatePending: &now}); err != nil {
			return "", err
		}
	}
	id, err := r.engine.Create(ctx, call)
	switch {
	case engine.Refused(err):
		// Nothing was created. The mark stays, because removing it would trigger a reconcile and a create in a loop:
		// the reason tells the next sync, and a deletion, that no object is left behind.
		return "", &permanentError{reason: reasonCreateRejected, err: err}
	case engine.RetryableRefused(err):
		// The provider asks to retry the create, and the reason tells the next sync that nothing was created.
		return "", &refusalError{err: err}
	case err != nil:
		return "", err
	}
	if err := r.annotate(ctx, m, map[string]*string{api.AnnotationExternalName: &id, api.AnnotationCreatePending: nil}); err != nil {
		return "", fmt.Errorf("record external name %q: %w", id, err)
	}
	r.normalEvent(m.obj, "Created", "Create", fmt.Sprintf("created external object %s", id))
	return id, nil
}
