package controller

import (
	"context"
	"errors"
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
		if client.IgnoreNotFound(err) == nil {
			// An object that is gone without its finalizer has no drift left to count.
			r.drift.mark(r.gvk.GroupKind(), req.NamespacedName, false)
		}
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
	// A synced resource manages its object, so the refusal of an earlier create no longer says anything about it.
	st.CreateRejected = false
	return nil
}

// result makes permanent and non-retryable errors wait for the drift interval, so that they never hot-loop.
func (r *Reconciler) result(ctx context.Context, err error) (ctrl.Result, error) {
	interval := r.resource.Spec.Drift.Interval.Duration
	next := ctrl.Result{RequeueAfter: interval + rand.N(interval/10+1)} // #nosec G404 -- jitter, not a secret.
	kind, delay := decideRequeue(err)
	switch kind {
	case requeueBackoff:
		return ctrl.Result{}, err
	case requeueRetryAfter:
		return ctrl.Result{RequeueAfter: delay}, nil
	case requeueTerminal:
		log.FromContext(ctx).Error(err, "sync failed; next attempt after the drift interval", "reason", reasonOf(err))
	}
	return next, nil
}
