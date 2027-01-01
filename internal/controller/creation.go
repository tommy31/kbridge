package controller

import (
	"context"
	"fmt"
	"kbridge/internal/api"
	"kbridge/internal/engine"
	"time"
)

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

// notVisible reports an object that exists but that the API does not show.
func notVisible(id string) error {
	return fmt.Errorf("external object %q not found; it may not be visible yet", id)
}

// createAndRead creates the external object and reads it back.
func (r *Reconciler) createAndRead(ctx context.Context, p *pass) error {
	if p.st.CreateRejected {
		// The refusal of the last create is forgotten before the next one is sent: a crash during this create
		// must leave it pending, not refused.
		p.st.CreateRejected = false
		p.st.set(condSynced, false, reasonCreatePending, "creating the external object again after the provider refused it")
		if err := r.writeStatus(ctx, p.m, *p.st); err != nil {
			return err
		}
	}
	id, err := r.create(ctx, p.m, p.call)
	if err != nil {
		p.st.CreateRejected = reasonOf(err) == reasonCreateRejected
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
