// Package providerconfig resolves a ProviderConfig and its credentials into the base call of a managed resource.
package providerconfig

import (
	"context"
	"fmt"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// maxMessage bounds condition messages so that a verbose API error cannot bloat the object.
const maxMessage = 1024

// Kind tells which condition reason a failed resolution gets, which is what the user must fix.
type Kind int

const (
	// KindProviderConfig marks a ProviderConfig that is missing, misdeclared or does not fit the resource.
	KindProviderConfig Kind = iota + 1
	// KindCredentials marks credentials that are missing or incomplete.
	KindCredentials
)

// Error is a resolution failure that retrying soon cannot fix.
type Error struct {
	Kind Kind
	Err  error
}

// Error implements the error interface.
func (e *Error) Error() string { return e.Err.Error() }

// Unwrap lets errors.As reach the wrapped error.
func (e *Error) Unwrap() error { return e.Err }

// failf builds an Error of kind with a formatted message.
func failf(kind Kind, format string, args ...any) error {
	return &Error{Kind: kind, Err: fmt.Errorf(format, args...)}
}

// Resolved is the base call of a managed resource and the ProviderConfig spec it was built from.
type Resolved struct {
	Call engine.Call
	Spec api.ProviderConfigSpec
}

// Resolver resolves ProviderConfigs and their credentials for the resources of a descriptor set.
type Resolver struct {
	// configs reads ProviderConfigs and may be cached; secrets reads credential Secrets and must not be.
	configs client.Reader
	creds   *credentialStore
}

// NewResolver returns a resolver that reads Secrets of namespace and reuses their credentials for ttl.
func NewResolver(configs, secrets client.Reader, namespace string, ttl time.Duration) *Resolver {
	return &Resolver{configs: configs, creds: newCredentialStore(secrets, namespace, ttl)}
}

// Resolve returns the base call of res for the ProviderConfig name, which must allow namespace.
func (r *Resolver) Resolve(ctx context.Context, res *descriptor.Resource, name, namespace string) (Resolved, error) {
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	if err := r.configs.Get(ctx, client.ObjectKey{Name: name}, pc); err != nil {
		if apierrors.IsNotFound(err) {
			// The credentials of a deleted ProviderConfig are dropped, so that its Secret values do not outlive it.
			r.creds.forget(name)
			return Resolved{}, failf(KindProviderConfig, "ProviderConfig %q not found", name)
		}
		return Resolved{}, err
	}
	spec, err := Spec(pc)
	if err := checkSpec(res, name, namespace, spec, err); err != nil {
		return Resolved{}, err
	}
	values, err := r.creds.get(ctx, pc, spec, res.Provider().Spec.Auth.Type)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{
		Call: engine.Call{
			Resource: res, Credentials: values, LimiterKey: name,
			Endpoint: spec.Endpoint, InsecureTLS: spec.InsecureSkipTLSVerify, AllowHTTP: spec.InsecureAllowHTTP,
		},
		Spec: spec,
	}, nil
}

// checkSpec returns the failure of a ProviderConfig whose spec cannot serve res in namespace, or nil.
func checkSpec(res *descriptor.Resource, name, namespace string, spec api.ProviderConfigSpec, decodeErr error) error {
	switch {
	case decodeErr != nil:
		return failf(KindProviderConfig, "%w", decodeErr)
	case spec.Provider != res.Spec.Provider:
		return failf(KindProviderConfig, "ProviderConfig %q is for provider %q, not %q", name, spec.Provider, res.Spec.Provider)
	case !spec.Allows(namespace):
		return failf(KindProviderConfig, "ProviderConfig %q does not allow namespace %q", name, namespace)
	}
	return checkAddress(res, name, spec)
}

// checkAddress lets only a self-hosted provider take its address, and how far it trusts the connection, from the ProviderConfig.
func checkAddress(res *descriptor.Resource, name string, spec api.ProviderConfigSpec) error {
	provider := res.Spec.Provider
	switch selfHosted := res.Provider().Spec.SelfHosted; {
	case selfHosted && spec.Endpoint == "":
		return failf(KindProviderConfig, "ProviderConfig %q needs endpoint: provider %q is self-hosted", name, provider)
	case !selfHosted && spec.Endpoint != "":
		return failf(KindProviderConfig, "ProviderConfig %q sets endpoint, which the descriptor of provider %q fixes", name, provider)
	case !selfHosted && spec.InsecureSkipTLSVerify:
		return failf(KindProviderConfig, "ProviderConfig %q sets insecureSkipTLSVerify, which only a self-hosted provider accepts", name)
	case !selfHosted && spec.InsecureAllowHTTP:
		return failf(KindProviderConfig, "ProviderConfig %q sets insecureAllowHTTP, which only a self-hosted provider accepts", name)
	case strings.HasPrefix(spec.Endpoint, "http://") && !spec.InsecureAllowHTTP:
		return failf(KindProviderConfig, "ProviderConfig %q has an http endpoint, which needs insecureAllowHTTP: true", name)
	}
	return nil
}

// SetCondition records a condition on the status of pc at its current generation; the caller patches the object.
func SetCondition(pc *unstructured.Unstructured, condType string, ok bool, reason, message string) error {
	var status struct {
		Conditions []metav1.Condition `json:"conditions,omitempty"`
	}
	raw, _, err := unstructured.NestedMap(pc.Object, "status")
	if err == nil {
		err = runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &status)
	}
	if err != nil {
		return fmt.Errorf("decode status: %w", err)
	}
	value := metav1.ConditionFalse
	if ok {
		value = metav1.ConditionTrue
	}
	if len(message) > maxMessage {
		message = message[:maxMessage]
	}
	meta.SetStatusCondition(&status.Conditions, metav1.Condition{
		Type: condType, Status: value, Reason: reason, Message: message, ObservedGeneration: pc.GetGeneration(),
	})
	encoded, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&status)
	if err != nil {
		return fmt.Errorf("encode status: %w", err)
	}
	pc.Object["status"] = encoded
	return nil
}
