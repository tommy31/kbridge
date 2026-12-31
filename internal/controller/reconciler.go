package controller

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
	"kbridge/internal/providerconfig"
)

// eventRecorder is the part of the Kubernetes events API the reconciler uses.
type eventRecorder interface {
	Eventf(regarding runtime.Object, related runtime.Object, eventtype, reason, action, note string, args ...any)
}

// Reconciler converges the managed resources of one descriptor with their external objects.
type Reconciler struct {
	client client.Client
	// reader bypasses the cache, whose stale observedGeneration would pass for user intent and revert an external change.
	reader    client.Reader
	resource  *descriptor.Resource
	gvk       schema.GroupVersionKind
	engine    *engine.Engine
	providers *providerconfig.Resolver
	events    eventRecorder
	drift     *driftTracker
	// adoptions remembers the external objects that the adoption lookups of this kind read.
	adoptions adoptionIndex
}

// permanentError is a failure that retrying soon cannot fix.
type permanentError struct {
	reason string
	err    error
}

// Condition reasons shared by several permanent errors.
const (
	reasonCredentials    = "CredentialsError"
	reasonSecret         = "SecretError"
	reasonProviderConfig = "ProviderConfigError"
	// reasonAdoption marks an adopt annotation that kbridge cannot follow without guessing.
	reasonAdoption = "AdoptionError"
	// reasonCreatePending marks a create whose outcome is unknown, for an object that only its identifier can find.
	reasonCreatePending = "CreatePending"
	// reasonCreateRejected marks a create that the provider refused before it changed anything.
	reasonCreateRejected = "CreateRejected"
)

// permanent builds a permanentError with a formatted message.
func permanent(reason, format string, args ...any) error {
	return &permanentError{reason: reason, err: fmt.Errorf(format, args...)}
}

// Error implements the error interface.
func (e *permanentError) Error() string { return e.err.Error() }

// Unwrap lets errors.As reach the wrapped error.
func (e *permanentError) Unwrap() error { return e.err }

// refusalError is a create that the provider refused with a retryable status before it stored anything. The sync
// is retried like any retryable API error, and the condition reason marks the create as refused.
type refusalError struct{ err error }

// Error implements the error interface.
func (e *refusalError) Error() string { return e.err.Error() }

// Unwrap lets errors.As reach the API error.
func (e *refusalError) Unwrap() error { return e.err }

// newObject returns an empty object of the managed kind.
func (r *Reconciler) newObject() *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(r.gvk)
	return obj
}

// Reconcile converges one managed resource and records the outcome in its status.
func (r *Reconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	obj := r.newObject()
	if err := r.getManaged(ctx, req.NamespacedName, obj); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	m := managed{obj: obj}
	if !obj.GetDeletionTimestamp().IsZero() {
		return r.finalize(ctx, m)
	}
	if err := r.addFinalizer(ctx, obj); err != nil {
		return ctrl.Result{}, err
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

// pass is the state of one sync of a managed resource.
type pass struct {
	m      managed
	st     *status
	policy descriptor.DriftPolicy
	call   engine.Call
	obs    engine.Observation
}

// sync reads the external object, creates or recovers it when absent, then converges it.
func (r *Reconciler) sync(ctx context.Context, m managed, st *status) error {
	call, err := r.prepare(ctx, m)
	if err != nil {
		return err
	}
	p := &pass{m: m, st: st, policy: m.driftPolicy(r.resource), call: call}
	var versions map[string]string
	if p.call.Vars.Secrets, versions, err = r.secretInputs(ctx, m, p.call.Vars.Spec); err != nil {
		return err
	}
	st.rotated = rotatedRefs(st.SecretVersions, versions)
	if p.obs, err = r.observe(ctx, p.call); err != nil {
		return err
	}
	if proceed, err := r.ensure(ctx, p); !proceed || err != nil {
		return err
	}
	if err := r.converge(ctx, p); err != nil {
		return err
	}
	st.SecretVersions = versions
	return nil
}

// prepare resolves the ProviderConfig and its credentials, then builds the expression variables.
func (r *Reconciler) prepare(ctx context.Context, m managed) (engine.Call, error) {
	resolved, err := r.providers.Resolve(ctx, r.resource, m.providerConfigRef(), m.obj.GetNamespace())
	if err != nil {
		return engine.Call{}, permanentFrom(err)
	}
	desired, err := m.forProvider()
	if err != nil {
		return engine.Call{}, err
	}
	call := resolved.Call
	call.Vars = m.vars(desired, resolved.Spec.Values)
	return call, nil
}

// permanentFrom gives a ProviderConfig or credentials failure the condition reason of its kind; other errors pass unchanged.
func permanentFrom(err error) error {
	var perr *providerconfig.Error
	if !errors.As(err, &perr) {
		return err
	}
	reason := reasonProviderConfig
	if perr.Kind == providerconfig.KindCredentials {
		reason = reasonCredentials
	}
	return permanent(reason, "%w", err)
}

// result makes permanent and non-retryable errors wait for the drift interval, so that they never hot-loop.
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
	var refusal *refusalError
	var apiErr *engine.APIError
	switch {
	case errors.As(err, &perm):
		return perm.reason
	case errors.As(err, &refusal):
		return reasonCreateRejected
	case errors.As(err, &apiErr):
		return "APIError"
	}
	return "ReconcileError"
}
