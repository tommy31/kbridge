package controller

import (
	"context"
	"errors"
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
