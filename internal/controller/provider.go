package controller

import (
	"context"
	"errors"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"kbridge/internal/engine"
	"kbridge/internal/providerconfig"
)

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

// dependents returns the requests of the managed resources that name the ProviderConfig pc. A resource that failed
// without it would otherwise wait for the drift interval to sync, or to finish its deletion.
func (r *Reconciler) dependents(ctx context.Context, pc client.Object) []reconcile.Request {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(r.gvk.GroupVersion().WithKind(r.gvk.Kind + "List"))
	if err := r.listCachedManaged(ctx, list); err != nil {
		log.FromContext(ctx).Error(err, "listing the resources of a changed ProviderConfig; they sync after the drift interval",
			"providerConfig", pc.GetName())
		return nil
	}
	var requests []reconcile.Request
	for i := range list.Items {
		if m := (managed{obj: &list.Items[i]}); m.providerConfigRef() == pc.GetName() {
			requests = append(requests, reconcile.Request{NamespacedName: m.key()})
		}
	}
	return requests
}
