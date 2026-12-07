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

// secretInputs reads the values that the secretRefs fields set in the spec point to, from
// Secrets of the namespace of the resource, and puts them in the call variables. It returns
// the version of each Secret read, never its value, so that a change can be detected.
func (r *Reconciler) secretInputs(ctx context.Context, m managed, vars map[string]any) (values map[string]any, versions map[string]string, err error) {
	values, versions = map[string]any{}, map[string]string{}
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

// secretValue reads one key of a Secret whose owner allowed its export. The read bypasses
// the cache, so that the controller never watches or stores every Secret of the cluster.
func (r *Reconciler) secretValue(ctx context.Context, namespace, name, key string) (value, version string, err error) {
	var s corev1.Secret
	err = r.reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &s)
	switch {
	case apierrors.IsNotFound(err):
		return "", "", secretError("secret %s/%s not found", namespace, name)
	case err != nil:
		return "", "", fmt.Errorf("read secret %s/%s: %w", namespace, name, err)
	case s.Annotations[api.AnnotationAllowExport] != "true":
		return "", "", secretError("secret %s/%s does not allow export: set the annotation %s: \"true\" on it", namespace, name, api.AnnotationAllowExport)
	}
	raw, ok := s.Data[key]
	if !ok {
		return "", "", secretError("secret %s/%s has no key %q", namespace, name, key)
	}
	return string(raw), string(s.UID) + "/" + s.ResourceVersion, nil
}

// secretError is a missing or unexported Secret, which waits for a fix rather than a retry.
func secretError(format string, args ...any) error {
	return &permanentError{reason: "SecretError", err: fmt.Errorf(format, args...)}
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
