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

// deleteExternal returns the name of the external object it deleted, or "" when the policy orphans it or nothing was created.
func (r *Reconciler) deleteExternal(ctx context.Context, m managed) (string, error) {
	if m.deletionPolicy() == api.DeletionOrphan || (m.externalName() == "" && !m.createPending()) {
		return "", nil
	}
	if m.externalName() == "" && r.resource.ReadNeedsID() {
		return "", r.releasePending(m)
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

// releasePending decides the deletion of a resource whose create has no recorded result, for an object that only its
// identifier can find: a refused create left nothing to delete, any other outcome may have left an object.
func (r *Reconciler) releasePending(m managed) error {
	st, err := m.status()
	if err != nil {
		return err
	}
	if st.createRejected() {
		return nil
	}
	return permanent(reasonCreatePending,
		"a previous create may have succeeded, and the object cannot be looked up without its identifier; "+
			"set %s to its identifier to delete it, or remove %s to release the resource without deleting anything",
		api.AnnotationExternalName, api.AnnotationCreatePending)
}
