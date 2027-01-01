package controller

import (
	"context"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// ensureAction is the step that makes the external object of a sync exist.
type ensureAction string

const (
	// ensureNothing keeps the object as it is: it exists under its recorded identifier.
	ensureNothing ensureAction = "Nothing"
	// ensureAdopt takes over the object that an interrupted create of this resource left.
	ensureAdopt ensureAction = "Adopt"
	// ensureRefuseExisting stops at an object that exists while this resource did not create it.
	ensureRefuseExisting ensureAction = "RefuseExisting"
	// ensureResumeCreate finds or creates the object of an interrupted create, from the name that the spec gives.
	ensureResumeCreate ensureAction = "ResumeCreate"
	// ensureWaitVisible waits for a new object that the API does not show yet.
	ensureWaitVisible ensureAction = "WaitVisible"
	// ensureRecreate creates the object again after an external deletion, under the Reapply policy.
	ensureRecreate ensureAction = "Recreate"
	// ensureLeaveDeleted leaves the object deleted after an external deletion, under the Alert and Ignore policies.
	ensureLeaveDeleted ensureAction = "LeaveDeleted"
	// ensureCreate creates the object.
	ensureCreate ensureAction = "Create"
)

// ensureFacts is what a sync knows about the external object before it makes the object exist.
type ensureFacts struct {
	// exists reports that the last read found the object.
	exists bool
	// hasID reports that the resource records the external identifier.
	hasID bool
	// createPending reports that a create started without its result being recorded.
	createPending bool
	// readNeedsID reports that the read finds the object only by its identifier.
	readNeedsID bool
	// createRejected reports that the last create was refused, so that nothing was created.
	createRejected bool
	// lookupEmpty reports that the adopt lookup ran and found no object.
	lookupEmpty bool
	// neverSynced reports that the resource was never synced, so that its object may not be visible yet.
	neverSynced bool
	policy      descriptor.DriftPolicy
}

// decideEnsure chooses the step that makes the external object exist. The rules, in order:
//   - an object that exists under its identifier needs nothing;
//   - an object that exists while no identifier is recorded is adopted when an interrupted create of this resource may
//     have made it, and refused when the resource started no create or when its create was refused;
//   - an interrupted create whose name the spec gives is resumed, unless the create was refused or the adopt lookup found nothing;
//   - a missing object with an identifier that was never synced is waited for, since the API may not show it yet;
//   - a missing object with an identifier is recreated under Reapply and left deleted otherwise;
//   - any other missing object is created.
func decideEnsure(f ensureFacts) ensureAction {
	switch {
	case f.exists && f.hasID:
		return ensureNothing
	case f.exists && f.createPending && !f.createRejected:
		return ensureAdopt
	case f.exists:
		return ensureRefuseExisting
	case !f.hasID && f.createPending && f.readNeedsID && !f.createRejected && !f.lookupEmpty:
		return ensureResumeCreate
	case f.hasID && f.neverSynced:
		return ensureWaitVisible
	case f.hasID && f.policy == descriptor.DriftReapply:
		return ensureRecreate
	case f.hasID:
		return ensureLeaveDeleted
	}
	return ensureCreate
}

// ensure makes the external object exist; proceed is false when the drift policy leaves it deleted.
func (r *Reconciler) ensure(ctx context.Context, p *pass) (proceed bool, err error) {
	lookupEmpty, err := r.adoptionLookup(ctx, p)
	if err != nil {
		return false, err
	}
	switch action := decideEnsure(r.factsForEnsure(p, lookupEmpty)); action {
	case ensureNothing:
		return true, nil
	case ensureLeaveDeleted:
		r.noteExternalDeletion(ctx, p)
		p.st.set(condSynced, p.policy == descriptor.DriftIgnore, "ExternallyDeleted", "drift policy "+string(p.policy)+" leaves it deleted")
		r.drift.mark(r.gvk.GroupKind(), p.m.key(), p.policy == descriptor.DriftAlert)
		return false, nil
	default:
		if err := r.apply(ctx, p, action); err != nil {
			return false, err
		}
		return true, nil
	}
}

// factsForEnsure gathers the facts that decideEnsure reads from the pass and the resource.
func (r *Reconciler) factsForEnsure(p *pass, lookupEmpty bool) ensureFacts {
	return ensureFacts{
		exists:         p.obs.Exists,
		hasID:          p.call.Vars.ID != "",
		createPending:  p.m.createPending(),
		readNeedsID:    r.resource.ReadNeedsID(),
		createRejected: p.st.CreateRejected,
		lookupEmpty:    lookupEmpty,
		neverSynced:    p.st.ObservedGeneration == 0,
		policy:         p.policy,
	}
}

// apply runs the step that decideEnsure chose. A create or a resume clears the rotated Secrets, since the request sends their values.
func (r *Reconciler) apply(ctx context.Context, p *pass, action ensureAction) error {
	var err error
	switch action {
	case ensureAdopt:
		p.call.Vars.ID, err = r.adopt(ctx, p.m, p.call)
		return err
	case ensureRefuseExisting:
		return permanent("AlreadyExists",
			"an external object already exists for this spec; set the %s annotation to adopt it", api.AnnotationExternalName)
	case ensureWaitVisible:
		return notVisible(p.call.Vars.ID)
	case ensureResumeCreate:
		err = r.resumeCreate(ctx, p)
	case ensureRecreate:
		r.noteExternalDeletion(ctx, p)
		err = r.createAndRead(ctx, p)
	default:
		err = r.createAndRead(ctx, p)
	}
	if err == nil {
		// The create or the next update sends the current values.
		p.st.rotated = nil
	}
	return err
}

// noteExternalDeletion reports the deletion and clears the observed state, which describes an object that no longer exists.
func (r *Reconciler) noteExternalDeletion(ctx context.Context, p *pass) {
	r.reportDrift(ctx, p.m, driftReport{policy: p.policy, reason: "ExternallyDeleted"})
	// The observed state describes a deleted object; a recreate in the same sync restores it before dependents see a gap.
	p.st.AtProvider = nil
	p.st.set(condReady, false, "ExternallyDeleted", "the external object was deleted outside kbridge")
}

// observe reports absent, without any call, an object whose lookup needs a name it does not have yet.
func (r *Reconciler) observe(ctx context.Context, call engine.Call) (engine.Observation, error) {
	if call.Vars.ID == "" && r.resource.ReadNeedsID() {
		return engine.Observation{}, nil
	}
	return r.engine.Read(ctx, call)
}
