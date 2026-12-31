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
	// reader bypasses the cache, whose stale observedGeneration would pass for user intent and revert an external change.
	reader   client.Reader
	resource *descriptor.Resource
	gvk      schema.GroupVersionKind
	engine   *engine.Engine
	creds    *credentialStore
	events   eventRecorder
	drift    *driftTracker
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
	r.events.Eventf(p.m.obj, nil, corev1.EventTypeNormal, "Adopted", "Adopt", "adopted external object %s, which an interrupted create left", id)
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
	r.events.Eventf(p.m.obj, nil, corev1.EventTypeNormal, "Adopted", "Adopt", "adopted external object %s, which %s identifies", id, api.AnnotationAdopt)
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
	if err := r.reader.List(ctx, list); err != nil {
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

// observe reports absent, without any call, an object whose lookup needs a name it does not have yet.
func (r *Reconciler) observe(ctx context.Context, call engine.Call) (engine.Observation, error) {
	if call.Vars.ID == "" && r.resource.ReadNeedsID() {
		return engine.Observation{}, nil
	}
	return r.engine.Read(ctx, call)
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
	r.events.Eventf(m.obj, nil, corev1.EventTypeNormal, "Adopted", "Adopt", "adopted external object %s, which an interrupted create left", id)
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
	case err != nil:
		return "", err
	}
	if err := r.annotate(ctx, m, map[string]*string{api.AnnotationExternalName: &id, api.AnnotationCreatePending: nil}); err != nil {
		return "", fmt.Errorf("record external name %q: %w", id, err)
	}
	r.events.Eventf(m.obj, nil, corev1.EventTypeNormal, "Created", "Create", "created external object %s", id)
	return id, nil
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
	r.events.Eventf(p.m.obj, nil, corev1.EventTypeNormal, "Updated", "Update", "updated external object %s: %s", call.Vars.ID, strings.Join(fields, ", "))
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
	r.events.Eventf(m.obj, nil, corev1.EventTypeWarning, d.reason, "DetectDrift", "%s", d.note())
	slog.WarnContext(ctx, "drift detected", "group", gk.Group, "kind", gk.Kind, "namespace", m.obj.GetNamespace(),
		"name", m.obj.GetName(), "reason", d.reason, "fields", d.fields, "policy", string(d.policy))
}

// annotate patches the annotations; a nil value removes the key.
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
		r.events.Eventf(m.obj, nil, corev1.EventTypeNormal, "Deleted", "Delete", "deleted external object %s", id)
	case name != "":
		r.events.Eventf(m.obj, nil, corev1.EventTypeNormal, "Orphaned", "Orphan", "left external object %s in place; deletion policy Orphan", name)
	}
	r.drift.mark(r.gvk.GroupKind(), m.key(), false)
	controllerutil.RemoveFinalizer(m.obj, api.Finalizer)
	return ctrl.Result{}, r.client.Update(ctx, m.obj)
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

// prepare resolves the ProviderConfig and its credentials, then builds the expression variables.
func (r *Reconciler) prepare(ctx context.Context, m managed) (engine.Call, error) {
	call, spec, err := connect(ctx, r.client, r.creds, r.resource, m.providerConfigRef(), m.obj.GetNamespace())
	if err != nil {
		return engine.Call{}, err
	}
	desired, err := m.forProvider()
	if err != nil {
		return engine.Call{}, err
	}
	call.Vars = m.vars(desired, spec.Values)
	return call, nil
}

// connect resolves the ProviderConfig name for a resource kind in namespace: the base call carries its address and credentials.
func connect(ctx context.Context, reader client.Reader, creds *credentialStore, res *descriptor.Resource, name, namespace string) (engine.Call, api.ProviderConfigSpec, error) {
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	if err := reader.Get(ctx, client.ObjectKey{Name: name}, pc); err != nil {
		if apierrors.IsNotFound(err) {
			return engine.Call{}, api.ProviderConfigSpec{}, permanent(reasonProviderConfig, "ProviderConfig %q not found", name)
		}
		return engine.Call{}, api.ProviderConfigSpec{}, err
	}
	spec, err := providerConfigSpec(pc)
	switch {
	case err != nil:
		return engine.Call{}, spec, permanent(reasonProviderConfig, "%w", err)
	case spec.Provider != res.Spec.Provider:
		return engine.Call{}, spec, permanent(reasonProviderConfig, "ProviderConfig %q is for provider %q, not %q", name, spec.Provider, res.Spec.Provider)
	case !spec.Allows(namespace):
		return engine.Call{}, spec, permanent(reasonProviderConfig, "ProviderConfig %q does not allow namespace %q", name, namespace)
	}
	if err := checkAddress(res, name, spec); err != nil {
		return engine.Call{}, spec, err
	}
	values, err := creds.get(ctx, pc, spec, res.Provider().Spec.Auth.Type)
	if err != nil {
		return engine.Call{}, spec, err
	}
	return engine.Call{
		Resource: res, Credentials: values, LimiterKey: name,
		Endpoint: spec.Endpoint, InsecureTLS: spec.InsecureSkipTLSVerify,
	}, spec, nil
}

// checkAddress lets only a self-hosted provider take its address, and its trust in a certificate, from the ProviderConfig.
func (r *Reconciler) checkAddress(name string, spec api.ProviderConfigSpec) error {
	return checkAddress(r.resource, name, spec)
}

// checkAddress lets only a self-hosted provider take its address, and its trust in a certificate, from the ProviderConfig.
func checkAddress(res *descriptor.Resource, name string, spec api.ProviderConfigSpec) error {
	provider := res.Spec.Provider
	switch selfHosted := res.Provider().Spec.SelfHosted; {
	case selfHosted && spec.Endpoint == "":
		return permanent(reasonProviderConfig, "ProviderConfig %q needs endpoint: provider %q is self-hosted", name, provider)
	case !selfHosted && spec.Endpoint != "":
		return permanent(reasonProviderConfig, "ProviderConfig %q sets endpoint, which the descriptor of provider %q fixes", name, provider)
	case !selfHosted && spec.InsecureSkipTLSVerify:
		return permanent(reasonProviderConfig, "ProviderConfig %q sets insecureSkipTLSVerify, which only a self-hosted provider accepts", name)
	}
	return nil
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
	var apiErr *engine.APIError
	switch {
	case errors.As(err, &perm):
		return perm.reason
	case errors.As(err, &apiErr):
		return "APIError"
	}
	return "ReconcileError"
}
