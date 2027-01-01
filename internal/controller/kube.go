package controller

// Every Kubernetes API call of the reconciler goes through the methods of this file, so that each call can be counted in one place.
//
// One reconciliation of a managed resource makes these calls:
//   - always: one uncached read of the object (getManaged);
//   - a live object: one status update (writeStatus) at the end of Reconcile, skipped only when its stored status cannot
//     be decoded;
//   - a live object without the finalizer: one cached update that adds it (addFinalizer);
//   - a sync: one uncached read of each Secret that a secretRefs field of the spec names (readSecret); one annotation
//     patch (annotate) when a create starts, one when it records its identifier, and one when an adoption records its
//     identifier; one more status update before a create that retries a refused one;
//   - an adopt annotation that looks for an existing object: one uncached list of the managed resources (listManaged);
//   - a deletion: one cached update that removes the finalizer (removeFinalizer) once the external object is gone, with
//     no status update on success, or one status update when the deletion fails;
//   - events (normalEvent, warningEvent): one for each creation, adoption, update, drift and deletion.
//
// A ProviderConfig that is created, or whose spec changes, makes one cached list of the managed resources of each kind
// (listCachedManaged), which sends no request to the API server.
//
// The reads of the ProviderConfig and its credentials made by providerconfig.Resolver are not in this list.

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"kbridge/internal/api"
)

// getManaged reads the managed object without the cache, whose stale observedGeneration would pass for user intent.
func (r *Reconciler) getManaged(ctx context.Context, key types.NamespacedName, obj *unstructured.Unstructured) error {
	return r.reader.Get(ctx, key, obj)
}

// readSecret reads a Secret without the cache, so that the controller never watches or stores every Secret of the cluster.
func (r *Reconciler) readSecret(ctx context.Context, key client.ObjectKey, s *corev1.Secret) error {
	return r.reader.Get(ctx, key, s)
}

// listManaged lists the managed resources of the kind without the cache.
func (r *Reconciler) listManaged(ctx context.Context, list *unstructured.UnstructuredList) error {
	return r.reader.List(ctx, list)
}

// listCachedManaged lists the managed resources of the kind from the cache, without copying them: the caller only reads them.
func (r *Reconciler) listCachedManaged(ctx context.Context, list *unstructured.UnstructuredList) error {
	return r.client.List(ctx, list, client.UnsafeDisableDeepCopy)
}

// addFinalizer adds the kbridge finalizer to the object and updates it, unless the finalizer is already there.
func (r *Reconciler) addFinalizer(ctx context.Context, obj *unstructured.Unstructured) error {
	if !controllerutil.AddFinalizer(obj, api.Finalizer) {
		return nil
	}
	return r.client.Update(ctx, obj)
}

// removeFinalizer removes the kbridge finalizer from the object and updates it, which lets the API delete the object.
func (r *Reconciler) removeFinalizer(ctx context.Context, obj *unstructured.Unstructured) error {
	controllerutil.RemoveFinalizer(obj, api.Finalizer)
	return r.client.Update(ctx, obj)
}

// writeStatus stores st in the object and sends it to the status subresource.
func (r *Reconciler) writeStatus(ctx context.Context, m managed, st status) error {
	if err := m.setStatus(st); err != nil {
		return err
	}
	return r.client.Status().Update(ctx, m.obj)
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

// normalEvent records a Normal event on obj with the given reason, action and note.
func (r *Reconciler) normalEvent(obj runtime.Object, reason, action, note string) {
	r.events.Eventf(obj, nil, corev1.EventTypeNormal, reason, action, "%s", note)
}

// warningEvent records a Warning event on obj with the given reason, action and note.
func (r *Reconciler) warningEvent(obj runtime.Object, reason, action, note string) {
	r.events.Eventf(obj, nil, corev1.EventTypeWarning, reason, action, "%s", note)
}
