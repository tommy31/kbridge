package controller

import (
	"errors"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

// kbridge writes these condition types on managed resources.
const (
	condReady  = "Ready"
	condSynced = "Synced"
)

// maxMessage bounds condition messages so that a verbose API error cannot bloat the object.
const maxMessage = 1024

// managed wraps an unstructured managed resource with typed accessors.
type managed struct {
	obj *unstructured.Unstructured
}

// statusFields mirrors the status fields kbridge writes.
type statusFields struct {
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	AtProvider         map[string]any     `json:"atProvider,omitempty"`
	LastSyncTime       *metav1.Time       `json:"lastSyncTime,omitempty"`
	// SecretVersions records which version of each referenced Secret was last sent, never its value.
	SecretVersions map[string]string `json:"secretVersions,omitempty"`
}

// status embeds the stored fields, because the converter cannot decode a struct with unexported fields.
type status struct {
	statusFields

	generation int64
	// rotated lists the secretRefs fields whose Secret changed since the last send.
	rotated []string
}

// set records a condition at the generation the status was loaded for.
func (s *status) set(condType string, ok bool, reason, message string) {
	value := metav1.ConditionFalse
	if ok {
		value = metav1.ConditionTrue
	}
	if len(message) > maxMessage {
		message = message[:maxMessage]
	}
	meta.SetStatusCondition(&s.Conditions, metav1.Condition{
		Type: condType, Status: value, Reason: reason, Message: message, ObservedGeneration: s.generation,
	})
}

// createRejected reports that the provider refused the last create of the resource, so that nothing was created.
func (s *status) createRejected() bool {
	synced := meta.FindStatusCondition(s.Conditions, condSynced)
	return synced != nil && synced.Reason == reasonCreateRejected
}

// status decodes the current status of the object.
func (m managed) status() (status, error) {
	s := status{generation: m.obj.GetGeneration()}
	raw, found, err := unstructured.NestedMap(m.obj.Object, "status")
	if err != nil || !found {
		return s, err
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &s.statusFields); err != nil {
		return s, fmt.Errorf("decode status: %w", err)
	}
	return s, nil
}

// setStatus encodes s into the object.
func (m managed) setStatus(s status) error {
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&s.statusFields)
	if err != nil {
		return fmt.Errorf("encode status: %w", err)
	}
	m.obj.Object["status"] = raw
	return nil
}

// forProvider returns the desired fields of the external object.
func (m managed) forProvider() (map[string]any, error) {
	v, found, err := unstructured.NestedMap(m.obj.Object, "spec", "forProvider")
	if err != nil {
		return nil, fmt.Errorf("spec.forProvider: %w", err)
	}
	if !found {
		return nil, errors.New("spec.forProvider is missing")
	}
	return v, nil
}

// specString returns a string field of spec, or "" when it is unset.
func (m managed) specString(field string) string {
	v, _, _ := unstructured.NestedString(m.obj.Object, "spec", field)
	return v
}

// providerConfigRef names the ProviderConfig of the resource.
func (m managed) providerConfigRef() string {
	return m.specString("providerConfigRef")
}

// driftPolicy returns the policy set on the resource, or the descriptor one.
func (m managed) driftPolicy(r *descriptor.Resource) descriptor.DriftPolicy {
	if p := m.specString("driftPolicy"); p != "" {
		return descriptor.DriftPolicy(p)
	}
	return r.Spec.Drift.Policy
}

// deletionPolicy returns the deletion policy, Delete when unset.
func (m managed) deletionPolicy() string {
	if p := m.specString("deletionPolicy"); p != "" {
		return p
	}
	return api.DeletionDelete
}

// externalName returns the recorded identifier of the external object.
func (m managed) externalName() string {
	return m.obj.GetAnnotations()[api.AnnotationExternalName]
}

// createPending reports whether a create call started without its result being recorded.
func (m managed) createPending() bool {
	_, ok := m.obj.GetAnnotations()[api.AnnotationCreatePending]
	return ok
}

// adoptFields returns the forProvider fields of the adopt annotation; asked is false without the annotation.
func (m managed) adoptFields() (fields []string, asked bool) {
	value, asked := m.obj.GetAnnotations()[api.AnnotationAdopt]
	for _, f := range strings.Split(value, ",") {
		if f = strings.TrimSpace(f); f != "" {
			fields = append(fields, f)
		}
	}
	return fields, asked
}

// key returns the namespaced name of the object.
func (m managed) key() types.NamespacedName {
	return types.NamespacedName{Namespace: m.obj.GetNamespace(), Name: m.obj.GetName()}
}

// vars builds the expression variables of the resource.
func (m managed) vars(spec map[string]any, config map[string]string) descriptor.Vars {
	o := m.obj
	return descriptor.Vars{
		Spec:   spec,
		Config: config,
		ID:     m.externalName(),
		Meta: map[string]any{
			"name": o.GetName(), "namespace": o.GetNamespace(), "uid": string(o.GetUID()),
			"generation": o.GetGeneration(), "labels": o.GetLabels(), "annotations": o.GetAnnotations(),
		},
	}
}
