package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// eventRecorder is the part of the Kubernetes events API the reconciler uses.
type eventRecorder interface {
	Eventf(regarding runtime.Object, related runtime.Object, eventtype, reason, action, note string, args ...any)
}

// Reconciler converges the managed resources of one descriptor with their external objects.
type Reconciler struct {
	client client.Client
	// reader bypasses the cache: a cached copy can predate the last status write, and its
	// stale observedGeneration would pass for user intent and revert an external change.
	reader   client.Reader
	resource *descriptor.Resource
	gvk      schema.GroupVersionKind
	engine   *engine.Engine
	creds    *credentialStore
	events   eventRecorder
	drift    *driftTracker
}

// permanentError is a failure that retrying soon cannot fix: the next attempt waits for the
// drift interval or for a change of the resource.
type permanentError struct {
	reason string
	err    error
}

// Error returns the message of the wrapped error.
func (e *permanentError) Error() string { return e.err.Error() }

// Unwrap returns the wrapped error.
func (e *permanentError) Unwrap() error { return e.err }

// driftReport describes one drift to report. An external deletion has no fields.
type driftReport struct {
	policy descriptor.DriftPolicy
	reason string
	fields []string
}

// changedOutside describes fields changed outside kbridge. The list follows a colon, so the
// sentence reads the same for one field or several.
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

// newObject returns an empty object of the managed kind.
func (r *Reconciler) newObject() *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(r.gvk)
	return obj
}

// Reconcile converges one managed resource and records the outcome in its status.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	obj := r.newObject()
	if err := r.reader.Get(ctx, req.NamespacedName, obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	m := managed{obj: obj}
	if !obj.GetDeletionTimestamp().IsZero() {
		return r.finalize(ctx, m)
	}
	if controllerutil.AddFinalizer(obj, api.Finalizer) {
		if err := r.client.Update(ctx, obj); err != nil {
			return ctrl.Result{}, err
		}
	}
	st, err := m.status()
	if err != nil {
		return ctrl.Result{}, err
	}
	syncErr := r.sync(ctx, m, &st)
	if syncErr != nil {
		st.set(condSynced, false, reasonOf(syncErr), syncErr.Error())
	}
	now := metav1.Now()
	st.LastSyncTime = &now
	if err := r.writeStatus(ctx, m, st); err != nil {
		return ctrl.Result{}, errors.Join(syncErr, err)
	}
	return r.result(ctx, syncErr)
}

// writeStatus stores st in the object and sends it to the status subresource.
func (r *Reconciler) writeStatus(ctx context.Context, m managed, st status) error {
	if err := m.setStatus(st); err != nil {
		return err
	}
	return r.client.Status().Update(ctx, m.obj)
}

// sync reads the external object, creates or recovers it when absent, then converges it.
func (r *Reconciler) sync(ctx context.Context, m managed, st *status) error {
	call, err := r.prepare(ctx, m)
	if err != nil {
		return err
	}
	var versions map[string]string
	if call.Vars.Secrets, versions, err = r.secretInputs(ctx, m, call.Vars.Spec); err != nil {
		return err
	}
	st.rotated = rotatedRefs(st.SecretVersions, versions)
	obs, err := r.observe(ctx, call)
	if err != nil {
		return err
	}
	if proceed, err := r.ensure(ctx, m, &call, &obs, st); !proceed || err != nil {
		return err
	}
	if err := r.converge(ctx, m, call, obs, st); err != nil {
		return err
	}
	st.SecretVersions = versions
	return nil
}

// ensure makes the external object exist: it adopts, recreates or creates it as the state
// of the resource requires. proceed is false when the drift policy leaves it deleted.
func (r *Reconciler) ensure(ctx context.Context, m managed, call *engine.Call, obs *engine.Observation, st *status) (proceed bool, err error) {
	id := call.Vars.ID
	switch {
	case obs.Exists && id == "":
		if call.Vars.ID, err = r.adopt(ctx, m, *call); err != nil {
			return false, err
		}
	case !obs.Exists && id == "" && m.createPending() && r.resource.ReadNeedsID():
		// Creating again could duplicate an object whose create response was lost.
		return false, &permanentError{reason: "CreatePending", err: fmt.Errorf(
			"a previous create may have succeeded, and the object cannot be looked up without its identifier; "+
				"set %s to its identifier, or remove %s to create it again", api.AnnotationExternalName, api.AnnotationCreatePending)}
	case !obs.Exists && id != "" && st.ObservedGeneration == 0:
		// The object was created but never synced: an eventually consistent API may not show it yet.
		return false, fmt.Errorf("external object %q not found; it may not be visible yet", id)
	case !obs.Exists && id != "":
		if !r.recreateAfterExternalDeletion(ctx, m, st) {
			return false, nil
		}
		fallthrough
	case !obs.Exists:
		if *obs, err = r.createAndRead(ctx, m, call, st); err != nil {
			return false, err
		}
		// The create sent the current values.
		st.rotated = nil
	}
	return true, nil
}

// observe reads the external object. An object whose lookup needs the external name cannot
// be found before it has one, so it is reported absent without any call.
func (r *Reconciler) observe(ctx context.Context, call engine.Call) (engine.Observation, error) {
	if call.Vars.ID == "" && r.resource.ReadNeedsID() {
		return engine.Observation{}, nil
	}
	return r.engine.Read(ctx, call)
}

// adopt records the name of an existing external object, but only when this resource started
// creating it. Any other match must be adopted explicitly, so that kbridge never takes over,
// and later deletes, an object it did not create.
func (r *Reconciler) adopt(ctx context.Context, m managed, call engine.Call) (string, error) {
	if !m.createPending() {
		return "", &permanentError{reason: "AlreadyExists", err: fmt.Errorf(
			"an external object already exists for this spec; set the %s annotation to adopt it", api.AnnotationExternalName)}
	}
	id, err := engine.ExternalName(ctx, call)
	if err != nil {
		return "", err
	}
	return id, r.annotate(ctx, m, map[string]*string{api.AnnotationExternalName: &id, api.AnnotationCreatePending: nil})
}

// recreateAfterExternalDeletion reports an external deletion and tells whether the policy
// asks to recreate the object.
func (r *Reconciler) recreateAfterExternalDeletion(ctx context.Context, m managed, st *status) bool {
	policy := m.driftPolicy(r.resource)
	r.reportDrift(ctx, m, driftReport{policy: policy, reason: "ExternallyDeleted"})
	// The last observed state describes an object that no longer exists. A recreate in the
	// same sync sets both again before the status is written, so dependents see no gap; a
	// rejected one leaves them telling the truth.
	st.AtProvider = nil
	st.set(condReady, false, "ExternallyDeleted", "the external object was deleted outside kbridge")
	if policy == descriptor.DriftReapply {
		return true
	}
	st.set(condSynced, policy == descriptor.DriftIgnore, "ExternallyDeleted", "drift policy "+string(policy)+" leaves it deleted")
	r.drift.mark(r.gvk.GroupKind(), m.key(), policy == descriptor.DriftAlert)
	return false
}

// createAndRead creates the external object and reads it back.
func (r *Reconciler) createAndRead(ctx context.Context, m managed, call *engine.Call, st *status) (engine.Observation, error) {
	id, err := r.create(ctx, m, *call)
	if err != nil {
		return engine.Observation{}, err
	}
	// The new object starts unsynced, so that an eventually consistent API that does not show
	// it yet is never taken for another external deletion. Only an accepted create may set
	// this: after a rejected one, the next sync must try to create the object again.
	st.ObservedGeneration = 0
	call.Vars.ID = id
	obs, err := r.engine.Read(ctx, *call)
	if err == nil && !obs.Exists {
		err = fmt.Errorf("external object %q not found; it may not be visible yet", id)
	}
	return obs, err
}

// create marks the create as pending, runs it and records the external name. The pending
// mark is kept on failure: a later read that finds the object knows this resource made it.
// It is written once, because each change of it triggers a new reconcile.
func (r *Reconciler) create(ctx context.Context, m managed, call engine.Call) (string, error) {
	if !m.createPending() {
		now := time.Now().UTC().Format(time.RFC3339)
		if err := r.annotate(ctx, m, map[string]*string{api.AnnotationCreatePending: &now}); err != nil {
			return "", err
		}
	}
	id, err := r.engine.Create(ctx, call)
	if err != nil {
		return "", err
	}
	if err := r.annotate(ctx, m, map[string]*string{api.AnnotationExternalName: &id, api.AnnotationCreatePending: nil}); err != nil {
		return "", fmt.Errorf("record external name %q: %w", id, err)
	}
	r.events.Eventf(m.obj, nil, corev1.EventTypeNormal, "Created", "Create", "created external object %s", id)
	return id, nil
}

// converge applies the spec to the external object according to the drift policy and
// records the outcome. A spec change from the user, or a new value in a referenced Secret,
// is always applied.
func (r *Reconciler) converge(ctx context.Context, m managed, call engine.Call, obs engine.Observation, st *status) error {
	immutable, mutable := r.split(engine.ChangedFields(call.Vars.Spec, obs.State))
	intent := m.obj.GetGeneration() != st.ObservedGeneration
	policy := m.driftPolicy(r.resource)
	if len(mutable) > 0 && !intent {
		r.reportDrift(ctx, m, driftReport{policy: policy, reason: "DriftDetected", fields: mutable})
	}
	fix := len(mutable) > 0 && (intent || policy == descriptor.DriftReapply)
	if fix || len(st.rotated) > 0 {
		changed := st.rotated
		if fix {
			changed = slices.Concat(changed, mutable)
		}
		var err error
		if obs, err = r.update(ctx, call, obs, changed); err != nil {
			return err
		}
		if immutable, mutable = r.split(engine.ChangedFields(call.Vars.Spec, obs.State)); fix && len(mutable) > 0 {
			return &permanentError{reason: "UpdateIneffective", err: fmt.Errorf("still different after the update: %s", strings.Join(mutable, ", "))}
		}
	}
	st.AtProvider = obs.State
	st.ObservedGeneration = m.obj.GetGeneration()
	st.set(condReady, true, "Available", "")
	r.syncedCondition(ctx, m, st, policy, driftReport{fields: immutable}, mutable)
	return nil
}

// syncedCondition sets Synced from the fields that still differ and reports immutable drift.
func (r *Reconciler) syncedCondition(ctx context.Context, m managed, st *status, policy descriptor.DriftPolicy, immutable driftReport, mutable []string) {
	drifted := false
	switch {
	case len(immutable.fields) > 0:
		r.reportDrift(ctx, m, driftReport{policy: policy, reason: "ImmutableDrift", fields: immutable.fields})
		st.set(condSynced, false, "ImmutableDrift", changedOutside(immutable.fields)+"; immutable, kbridge cannot revert it")
		drifted = policy != descriptor.DriftIgnore
	case len(mutable) > 0 && policy == descriptor.DriftAlert:
		st.set(condSynced, false, "Drifted", changedOutside(mutable)+"; drift policy Alert")
		drifted = true
	case len(mutable) > 0:
		st.set(condSynced, true, "DriftIgnored", changedOutside(mutable)+"; drift policy Ignore")
	default:
		st.set(condSynced, true, "Synced", "")
	}
	r.drift.mark(r.gvk.GroupKind(), m.key(), drifted)
}

// update converges the given fields and reads the object back.
func (r *Reconciler) update(ctx context.Context, call engine.Call, obs engine.Observation, fields []string) (engine.Observation, error) {
	call.Vars.Changed = fields
	call.Vars.Observed = obs.State
	if err := r.engine.Update(ctx, call); err != nil {
		return obs, err
	}
	after, err := r.engine.Read(ctx, call)
	if err == nil && !after.Exists {
		err = errors.New("external object disappeared during update")
	}
	return after, err
}

// split separates immutable fields, which no update can fix, from mutable ones.
func (r *Reconciler) split(fields []string) (immutable, mutable []string) {
	for _, f := range fields {
		if slices.Contains(r.resource.Spec.CRD.Immutable, f) {
			immutable = append(immutable, f)
		} else {
			mutable = append(mutable, f)
		}
	}
	return immutable, mutable
}

// reportDrift emits the drift event, metric and log; the Ignore policy reports nothing.
// Logs and events name fields, never their values, which may be sensitive.
func (r *Reconciler) reportDrift(ctx context.Context, m managed, d driftReport) {
	if d.policy == descriptor.DriftIgnore {
		return
	}
	gk := r.gvk.GroupKind()
	r.drift.detected.WithLabelValues(gk.Group, gk.Kind, string(d.policy)).Inc()
	r.events.Eventf(m.obj, nil, corev1.EventTypeWarning, d.reason, "DetectDrift", "%s", d.note())
	slog.WarnContext(ctx, "drift detected", "group", gk.Group, "kind", gk.Kind, "namespace", m.obj.GetNamespace(),
		"name", m.obj.GetName(), "reason", d.reason, "fields", d.fields, "policy", string(d.policy))
}

// annotate sets or removes annotations with a merge patch; a nil value removes the key.
func (r *Reconciler) annotate(ctx context.Context, m managed, values map[string]*string) error {
	patch := client.MergeFrom(m.obj.DeepCopy())
	ann := m.obj.GetAnnotations()
	if ann == nil {
		ann = map[string]string{}
	}
	for k, v := range values {
		if v == nil {
			delete(ann, k)
		} else {
			ann[k] = *v
		}
	}
	m.obj.SetAnnotations(ann)
	return r.client.Patch(ctx, m.obj, patch)
}

// finalize deletes or orphans the external object, then releases the resource.
func (r *Reconciler) finalize(ctx context.Context, m managed) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(m.obj, api.Finalizer) {
		return ctrl.Result{}, nil
	}
	if err := r.deleteExternal(ctx, m); err != nil {
		st, decodeErr := m.status()
		st.set(condSynced, false, reasonOf(err), err.Error())
		if werr := errors.Join(decodeErr, r.writeStatus(ctx, m, st)); werr != nil {
			return ctrl.Result{}, errors.Join(err, werr)
		}
		return r.result(ctx, err)
	}
	r.drift.mark(r.gvk.GroupKind(), m.key(), false)
	controllerutil.RemoveFinalizer(m.obj, api.Finalizer)
	return ctrl.Result{}, r.client.Update(ctx, m.obj)
}

// deleteExternal deletes the external object unless the policy orphans it or nothing was created.
func (r *Reconciler) deleteExternal(ctx context.Context, m managed) error {
	if m.deletionPolicy() == api.DeletionOrphan || (m.externalName() == "" && !m.createPending()) {
		return nil
	}
	call, err := r.prepare(ctx, m)
	if err != nil {
		return err
	}
	if call.Vars.ID == "" {
		// A crash interrupted a create: the name is recoverable when it derives from the spec.
		if call.Vars.ID, err = engine.ExternalName(ctx, call); err != nil {
			return err
		}
	}
	return r.engine.Delete(ctx, call)
}

// prepare resolves the ProviderConfig and its credentials, then builds the expression variables.
func (r *Reconciler) prepare(ctx context.Context, m managed) (engine.Call, error) {
	name := m.providerConfigRef()
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	if err := r.client.Get(ctx, client.ObjectKey{Name: name}, pc); err != nil {
		if apierrors.IsNotFound(err) {
			return engine.Call{}, configError("ProviderConfig %q not found", name)
		}
		return engine.Call{}, err
	}
	spec, err := providerConfigSpec(pc)
	switch {
	case err != nil:
		return engine.Call{}, &permanentError{reason: "ProviderConfigError", err: err}
	case spec.Provider != r.resource.Spec.Provider:
		return engine.Call{}, configError("ProviderConfig %q is for provider %q, not %q", name, spec.Provider, r.resource.Spec.Provider)
	case !spec.Allows(m.obj.GetNamespace()):
		return engine.Call{}, configError("ProviderConfig %q does not allow namespace %q", name, m.obj.GetNamespace())
	}
	creds, err := r.creds.get(ctx, pc, spec, r.resource.Provider().Spec.Auth.Type)
	if err != nil {
		return engine.Call{}, err
	}
	desired, err := m.forProvider()
	if err != nil {
		return engine.Call{}, err
	}
	return engine.Call{Resource: r.resource, Credentials: creds, LimiterKey: name, Vars: m.vars(desired, spec.Values)}, nil
}

// configError is a ProviderConfig problem that waits for a fix rather than a retry.
func configError(format string, args ...any) error {
	return &permanentError{reason: "ProviderConfigError", err: fmt.Errorf(format, args...)}
}

// result turns the sync outcome into a requeue decision. Permanent errors and non-retryable
// API errors wait for the drift interval instead of backing off, so they never hot-loop.
func (r *Reconciler) result(ctx context.Context, err error) (ctrl.Result, error) {
	interval := r.resource.Spec.Drift.Interval.Duration
	next := ctrl.Result{RequeueAfter: interval + rand.N(interval/10+1)} // #nosec G404 -- jitter, not a secret.
	var apiErr *engine.APIError
	var perm *permanentError
	switch {
	case err == nil:
		return next, nil
	case errors.As(err, &perm), errors.As(err, &apiErr) && !apiErr.Retryable:
		log.FromContext(ctx).Error(err, "sync failed; next attempt after the drift interval", "reason", reasonOf(err))
		return next, nil
	case errors.As(err, &apiErr) && apiErr.RetryAfter > 0:
		return ctrl.Result{RequeueAfter: apiErr.RetryAfter}, nil
	}
	return ctrl.Result{}, err
}

// reasonOf maps an error to a condition reason.
func reasonOf(err error) string {
	var perm *permanentError
	var apiErr *engine.APIError
	switch {
	case errors.As(err, &perm):
		return perm.reason
	case errors.As(err, &apiErr):
		return "APIError"
	}
	return "ReconcileError"
}
