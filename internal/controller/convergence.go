package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// driftStep is what a sync does about the mutable fields that differ from the spec.
type driftStep struct {
	// report records the difference as drift.
	report bool
	// revert sends the spec for the mutable fields that differ.
	revert bool
}

// decideDrift chooses what to do about mutable fields that differ from the spec. The rules:
//   - with no difference, nothing is done;
//   - a spec change is intended, so the difference is reverted and never reported as drift;
//   - without a spec change, the difference is reported, and reverted only under the Reapply policy.
func decideDrift(intent bool, policy descriptor.DriftPolicy, drifted bool) driftStep {
	return driftStep{report: drifted && !intent, revert: drifted && (intent || policy == descriptor.DriftReapply)}
}

// driftVerdict is the state that a drift leaves the Synced condition in.
type driftVerdict string

const (
	// verdictInSync means no field differs from the spec.
	verdictInSync driftVerdict = "InSync"
	// verdictIgnored means mutable fields differ and the policy ignores them, so Synced stays True.
	verdictIgnored driftVerdict = "Ignored"
	// verdictAlerted means mutable fields differ and the policy alerts, so Synced is False.
	verdictAlerted driftVerdict = "Alerted"
	// verdictImmutable means an immutable field differs, which no update can revert, so Synced is False.
	verdictImmutable driftVerdict = "Immutable"
)

// decideVerdict chooses the Synced state from the fields that still differ, and tells whether the object counts as
// drifted. The rules, in order:
//   - an immutable difference is a verdict of its own, and it counts as drift unless the policy is Ignore;
//   - a mutable difference under Alert is alerted, and counts as drift;
//   - any other mutable difference is ignored, and does not count as drift;
//   - with no difference, the object is in sync.
func decideVerdict(policy descriptor.DriftPolicy, immutable, mutable bool) (driftVerdict, bool) {
	switch {
	case immutable:
		return verdictImmutable, policy != descriptor.DriftIgnore
	case mutable && policy == descriptor.DriftAlert:
		return verdictAlerted, true
	case mutable:
		return verdictIgnored, false
	}
	return verdictInSync, false
}

// converge applies the spec according to the drift policy; a spec change or a rotated Secret is always applied.
func (r *Reconciler) converge(ctx context.Context, p *pass) error {
	spec, generation := p.call.Vars.Spec, p.m.obj.GetGeneration()
	immutable, mutable := r.resource.SplitImmutable(engine.ChangedFields(spec, p.obs.State))
	step := decideDrift(generation != p.st.ObservedGeneration, p.policy, len(mutable) > 0)
	if step.report {
		r.reportDrift(ctx, p.m, driftReport{policy: p.policy, reason: "DriftDetected", fields: mutable})
	}
	if step.revert || len(p.st.rotated) > 0 {
		changed := p.st.rotated
		if step.revert {
			changed = slices.Concat(changed, mutable)
		}
		if err := r.update(ctx, p, changed); err != nil {
			return err
		}
		immutable, mutable = r.resource.SplitImmutable(engine.ChangedFields(spec, p.obs.State))
		if step.revert && len(mutable) > 0 {
			return permanent("UpdateIneffective", "still different after the update: %s", strings.Join(mutable, ", "))
		}
	}
	p.st.AtProvider = p.obs.State
	p.st.ObservedGeneration = generation
	p.st.set(condReady, true, "Available", "")
	r.syncedCondition(ctx, p, immutable, mutable)
	return nil
}

// syncedCondition sets Synced from the fields that still differ, reports immutable drift, and records the drift gauge.
func (r *Reconciler) syncedCondition(ctx context.Context, p *pass, immutable, mutable []string) {
	verdict, drifted := decideVerdict(p.policy, len(immutable) > 0, len(mutable) > 0)
	switch verdict {
	case verdictImmutable:
		r.reportDrift(ctx, p.m, driftReport{policy: p.policy, reason: "ImmutableDrift", fields: immutable})
		p.st.set(condSynced, false, "ImmutableDrift", changedOutside(immutable)+"; immutable, kbridge cannot revert it")
	case verdictAlerted:
		p.st.set(condSynced, false, "Drifted", changedOutside(mutable)+"; drift policy Alert")
	case verdictIgnored:
		p.st.set(condSynced, true, "DriftIgnored", changedOutside(mutable)+"; drift policy Ignore")
	case verdictInSync:
		p.st.set(condSynced, true, "Synced", "")
	}
	r.drift.mark(r.gvk.GroupKind(), p.m.key(), drifted)
}

// update converges the given fields and reads the object back; its event names fields, never their values.
func (r *Reconciler) update(ctx context.Context, p *pass, fields []string) error {
	call := p.call
	call.Vars.Changed = fields
	call.Vars.Observed = p.obs.State
	if err := r.engine.Update(ctx, call); err != nil {
		return err
	}
	r.normalEvent(p.m.obj, "Updated", "Update", fmt.Sprintf("updated external object %s: %s", call.Vars.ID, strings.Join(fields, ", ")))
	after, err := r.engine.Read(ctx, call)
	if err == nil && !after.Exists {
		err = errors.New("external object disappeared during update")
	}
	if err != nil {
		return err
	}
	p.obs = after
	return nil
}
