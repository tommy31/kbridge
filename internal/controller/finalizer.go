package controller

import (
	"context"
	"errors"
	"fmt"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"kbridge/internal/api"
	"kbridge/internal/engine"
)

// deletionAction is what a deletion does with the external object of a resource.
type deletionAction string

const (
	// deletionLeave keeps the external object, under the Orphan policy.
	deletionLeave deletionAction = "Leave"
	// deletionRelease releases the resource without any request, since no object was created.
	deletionRelease deletionAction = "Release"
	// deletionRefuse keeps the resource, since a create may have made an object that only its identifier finds.
	deletionRefuse deletionAction = "Refuse"
	// deletionDelete deletes the external object.
	deletionDelete deletionAction = "Delete"
)

// deletionFacts is what a deletion knows about the external object of a resource.
type deletionFacts struct {
	// orphan reports the Orphan deletion policy.
	orphan bool
	// hasName reports that the resource records the external identifier.
	hasName bool
	// createPending reports that a create started without its result being recorded.
	createPending bool
	// readNeedsID reports that the read finds the object only by its identifier.
	readNeedsID bool
	// createRejected reports that the last create was refused, so that nothing was created.
	createRejected bool
}

// decideDeletion chooses what a deletion does with the external object. The rules, in order:
//   - the Orphan policy leaves the object in place;
//   - a resource with no identifier and no pending create created nothing, so it is released;
//   - a refused create without an identifier created nothing, so it is released;
//   - a pending create without an identifier, for a read that needs the identifier, is refused, since the create may
//     have made the object;
//   - any other object is deleted, under the identifier that the spec derives when none is recorded.
func decideDeletion(f deletionFacts) deletionAction {
	switch {
	case f.orphan:
		return deletionLeave
	case !f.hasName && !f.createPending:
		return deletionRelease
	case !f.hasName && f.createRejected:
		return deletionRelease
	case !f.hasName && f.readNeedsID:
		return deletionRefuse
	}
	return deletionDelete
}

// finalize deletes or orphans the external object, then releases the resource.
func (r *Reconciler) finalize(ctx context.Context, m managed) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(m.obj, api.Finalizer) {
		return ctrl.Result{}, nil
	}
	id, err := r.deleteExternal(ctx, m)
	if err != nil {
		st, decodeErr := m.status()
		st.set(condSynced, false, reasonOf(err), err.Error())
		if werr := errors.Join(decodeErr, r.writeStatus(ctx, m, st)); werr != nil {
			return ctrl.Result{}, errors.Join(err, werr)
		}
		return r.result(ctx, err)
	}
	switch name := m.externalName(); {
	case id != "":
		r.normalEvent(m.obj, "Deleted", "Delete", fmt.Sprintf("deleted external object %s", id))
	case name != "":
		r.normalEvent(m.obj, "Orphaned", "Orphan", fmt.Sprintf("left external object %s in place; deletion policy Orphan", name))
	}
	r.drift.mark(r.gvk.GroupKind(), m.key(), false)
	return ctrl.Result{}, r.removeFinalizer(ctx, m.obj)
}

// factsForDeletion gathers the facts of a deletion. The status is decoded only for a pending create without an
// identifier, which is the one case where the decision reads the refusal of the create from it.
func (r *Reconciler) factsForDeletion(m managed) (deletionFacts, error) {
	f := deletionFacts{
		orphan:        m.deletionPolicy() == api.DeletionOrphan,
		hasName:       m.externalName() != "",
		createPending: m.createPending(),
		readNeedsID:   r.resource.ReadNeedsID(),
	}
	if f.orphan || f.hasName || !f.createPending {
		return f, nil
	}
	st, err := m.status()
	if err != nil {
		return f, err
	}
	f.createRejected = st.CreateRejected
	return f, nil
}

// deleteExternal returns the name of the external object it deleted, or "" when the policy orphans it or nothing was created.
func (r *Reconciler) deleteExternal(ctx context.Context, m managed) (string, error) {
	facts, err := r.factsForDeletion(m)
	if err != nil {
		return "", err
	}
	switch decideDeletion(facts) {
	case deletionLeave, deletionRelease:
		return "", nil
	case deletionRefuse:
		return "", permanent(reasonCreatePending,
			"a previous create may have succeeded, and the object cannot be looked up without its identifier; "+
				"set %s to its identifier to delete it, or remove %s to release the resource without deleting anything",
			api.AnnotationExternalName, api.AnnotationCreatePending)
	}
	call, err := r.prepare(ctx, m)
	if err != nil {
		return "", err
	}
	if call.Vars.ID == "" {
		// A crash interrupted a create: the name is recoverable when it derives from the spec.
		if call.Vars.ID, err = engine.ExternalName(ctx, call); err != nil {
			return "", err
		}
	}
	return call.Vars.ID, r.engine.Delete(ctx, call)
}
