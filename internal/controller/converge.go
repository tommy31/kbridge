package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// driftReport describes one drift to report. An external deletion has no fields.
type driftReport struct {
	policy descriptor.DriftPolicy
	reason string
	fields []string
}

// changedOutside words the message so that it reads the same for one field or several.
func changedOutside(fields []string) string {
	return "changed outside kbridge: " + strings.Join(fields, ", ")
}

// note returns the event message of the drift: what happened, then the policy applied.
func (d driftReport) note() string {
	what := changedOutside(d.fields)
	if d.reason == "ExternallyDeleted" {
		what = "deleted outside kbridge"
	}
	return what + "; drift policy " + string(d.policy)
}

// converge applies the spec according to the drift policy; a spec change or a rotated Secret is always applied.
func (r *Reconciler) converge(ctx context.Context, p *pass) error {
	spec, generation := p.call.Vars.Spec, p.m.obj.GetGeneration()
	immutable, mutable := r.resource.SplitImmutable(engine.ChangedFields(spec, p.obs.State))
	intent := generation != p.st.ObservedGeneration
	if len(mutable) > 0 && !intent {
		r.reportDrift(ctx, p.m, driftReport{policy: p.policy, reason: "DriftDetected", fields: mutable})
	}
	fix := len(mutable) > 0 && (intent || p.policy == descriptor.DriftReapply)
	if fix || len(p.st.rotated) > 0 {
		changed := p.st.rotated
		if fix {
			changed = slices.Concat(changed, mutable)
		}
		if err := r.update(ctx, p, changed); err != nil {
			return err
		}
		if immutable, mutable = r.resource.SplitImmutable(engine.ChangedFields(spec, p.obs.State)); fix && len(mutable) > 0 {
			return permanent("UpdateIneffective", "still different after the update: %s", strings.Join(mutable, ", "))
		}
	}
	p.st.AtProvider = p.obs.State
	p.st.ObservedGeneration = generation
	p.st.set(condReady, true, "Available", "")
	r.syncedCondition(ctx, p, immutable, mutable)
	return nil
}

// syncedCondition sets Synced from the fields that still differ and reports immutable drift.
func (r *Reconciler) syncedCondition(ctx context.Context, p *pass, immutable, mutable []string) {
	drifted := false
	switch {
	case len(immutable) > 0:
		r.reportDrift(ctx, p.m, driftReport{policy: p.policy, reason: "ImmutableDrift", fields: immutable})
		p.st.set(condSynced, false, "ImmutableDrift", changedOutside(immutable)+"; immutable, kbridge cannot revert it")
		drifted = p.policy != descriptor.DriftIgnore
	case len(mutable) > 0 && p.policy == descriptor.DriftAlert:
		p.st.set(condSynced, false, "Drifted", changedOutside(mutable)+"; drift policy Alert")
		drifted = true
	case len(mutable) > 0:
		p.st.set(condSynced, true, "DriftIgnored", changedOutside(mutable)+"; drift policy Ignore")
	default:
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

// reportDrift names fields, never their values, which may be sensitive; the Ignore policy reports nothing.
func (r *Reconciler) reportDrift(ctx context.Context, m managed, d driftReport) {
	if d.policy == descriptor.DriftIgnore {
		return
	}
	gk := r.gvk.GroupKind()
	r.drift.detected.WithLabelValues(gk.Group, gk.Kind, string(d.policy)).Inc()
	r.warningEvent(m.obj, d.reason, "DetectDrift", d.note())
	slog.WarnContext(ctx, "drift detected", "group", gk.Group, "kind", gk.Kind, "namespace", m.obj.GetNamespace(),
		"name", m.obj.GetName(), "reason", d.reason, "fields", d.fields, "policy", string(d.policy))
}
