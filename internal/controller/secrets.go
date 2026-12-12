package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
)

// secretInputs returns the values the secretRefs fields point to, with the Secret versions that reveal a rotation.
func (r *Reconciler) secretInputs(ctx context.Context, m managed, vars map[string]any) (values, versions map[string]string, err error) {
	values, versions = map[string]string{}, map[string]string{}
	for _, field := range r.resource.Spec.SecretRefs {
		ref, ok := vars[field].(map[string]any)
		if !ok {
			continue
		}
		name, _ := ref["name"].(string)
		key, _ := ref["key"].(string)
		value, version, err := r.secretValue(ctx, m.obj.GetNamespace(), name, key)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", field, err)
		}
		values[field], versions[field] = value, version
	}
	return values, versions, nil
}

// secretValue reads without the cache, so that the controller never watches or stores every Secret of the cluster.
func (r *Reconciler) secretValue(ctx context.Context, namespace, name, key string) (value, version string, err error) {
	var s corev1.Secret
	err = r.reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &s)
	switch {
	case apierrors.IsNotFound(err):
		return "", "", permanent(reasonSecret, "secret %s/%s not found", namespace, name)
	case err != nil:
		return "", "", fmt.Errorf("read secret %s/%s: %w", namespace, name, err)
	case s.Annotations[api.AnnotationAllowExport] != "true":
		return "", "", permanent(reasonSecret, "secret %s/%s does not allow export: set the annotation %s: \"true\" on it", namespace, name, api.AnnotationAllowExport)
	}
	raw, ok := s.Data[key]
	if !ok {
		return "", "", permanent(reasonSecret, "secret %s/%s has no key %q", namespace, name, key)
	}
	return string(raw), string(s.UID) + "/" + s.ResourceVersion, nil
}

// rotatedRefs lists the fields whose Secret changed since the values were last sent.
func rotatedRefs(sent, current map[string]string) []string {
	var out []string
	for _, field := range slices.Sorted(maps.Keys(current)) {
		if sent[field] != current[field] {
			out = append(out, field)
		}
	}
	return out
}
