package ui

import (
	"maps"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/engine"
	"kbridge/internal/inventory"
)

// A managed resource is in one of these states.
const (
	stateSynced   = "synced"
	stateDrifted  = "drifted"
	stateFailing  = "failing"
	statePending  = "pending"
	stateDeleting = "deleting"
)

// overview is the whole page: what kbridge manages, and what could not be read.
type overview struct {
	GeneratedAt     time.Time            `json:"generatedAt"`
	ProviderConfigs []providerConfigView `json:"providerConfigs"`
	Resources       []resourceView       `json:"resources"`
	Categories      []categoryView       `json:"categories"`
	Errors          []string             `json:"errors"`
	// LogoSource is the address that a provider name and ".svg" complete, or empty without logos.
	LogoSource string `json:"logoSource,omitempty"`
	// Map tells the page to show the map.
	Map bool `json:"map,omitempty"`
}

// providerConfigView is one ProviderConfig; it names no Secret.
type providerConfigView struct {
	Name          string              `json:"name"`
	Provider      string              `json:"provider"`
	Endpoint      string              `json:"endpoint,omitempty"`
	Namespaces    []string            `json:"namespaces"`
	DiscoveryMode string              `json:"discoveryMode,omitempty"`
	Discovered    inventory.Condition `json:"discovered"`
}

// resourceView is one line of the table.
type resourceView struct {
	Provider       string    `json:"provider"`
	Group          string    `json:"group"`
	Kind           string    `json:"kind"`
	Namespace      string    `json:"namespace"`
	Name           string    `json:"name"`
	ProviderConfig string    `json:"providerConfig"`
	ExternalName   string    `json:"externalName,omitempty"`
	DriftPolicy    string    `json:"driftPolicy,omitempty"`
	DeletionPolicy string    `json:"deletionPolicy,omitempty"`
	State          string    `json:"state"`
	Reason         string    `json:"reason,omitempty"`
	Message        string    `json:"message,omitempty"`
	Created        time.Time `json:"created"`
	LastSync       string    `json:"lastSync,omitempty"`
}

// detailView is one managed resource, with its declared and observed fields side by side.
type detailView struct {
	resourceView

	DiscoveredBy string                `json:"discoveredBy,omitempty"`
	Conditions   []inventory.Condition `json:"conditions"`
	Fields       []fieldView           `json:"fields"`
}

// A field compares in one of these ways.
const (
	fieldSame       = "same"
	fieldDifferent  = "different"
	fieldUnobserved = "unobserved"
	fieldUnmanaged  = "unmanaged"
)

// fieldView is one top-level field of spec.forProvider or status.atProvider.
type fieldView struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Declared any    `json:"declared,omitempty"`
	Observed any    `json:"observed,omitempty"`
}

// newProviderConfigView summarises a ProviderConfig.
func newProviderConfigView(pc inventory.ProviderConfig) providerConfigView {
	v := providerConfigView{
		Name: pc.Object.GetName(), Provider: pc.Spec.Provider, Endpoint: pc.Spec.Endpoint, Namespaces: pc.Spec.AllowedNamespaces,
		Discovered: inventory.Find(inventory.Conditions(pc.Object), api.ConditionDiscovered),
	}
	if pc.Spec.Discovery != nil {
		v.DiscoveryMode = pc.Spec.Discovery.Mode
	}
	return v
}

// newResourceView summarises a managed resource.
func newResourceView(provider string, u unstructured.Unstructured) resourceView {
	ref, _, _ := unstructured.NestedString(u.Object, "spec", "providerConfigRef")
	lastSync, _, _ := unstructured.NestedString(u.Object, "status", "lastSyncTime")
	drift, _, _ := unstructured.NestedString(u.Object, "spec", "driftPolicy")
	deletion, _, _ := unstructured.NestedString(u.Object, "spec", "deletionPolicy")
	state, cause := stateOf(u)
	return resourceView{
		Provider: provider, Group: u.GroupVersionKind().Group, Kind: u.GetKind(), Namespace: u.GetNamespace(), Name: u.GetName(),
		ProviderConfig: ref, ExternalName: u.GetAnnotations()[api.AnnotationExternalName],
		DriftPolicy: drift, DeletionPolicy: deletion,
		State: state, Reason: cause.Reason, Message: cause.Message,
		Created: u.GetCreationTimestamp().Time, LastSync: lastSync,
	}
}

// stateOf sums up the conditions of a managed resource, and returns the condition that explains the state.
func stateOf(u unstructured.Unstructured) (string, inventory.Condition) {
	conditions := inventory.Conditions(u)
	synced, ready := inventory.Find(conditions, "Synced"), inventory.Find(conditions, "Ready")
	observed, _, _ := unstructured.NestedInt64(u.Object, "status", "observedGeneration")
	switch {
	case u.GetDeletionTimestamp() != nil:
		return stateDeleting, synced
	case synced.Status == "False" && slices.Contains([]string{"Drifted", "ImmutableDrift", "ExternallyDeleted"}, synced.Reason):
		return stateDrifted, synced
	case synced.Status == "False":
		return stateFailing, synced
	case ready.Status == "False":
		return stateFailing, ready
	case synced.Status != "True" || observed < u.GetGeneration():
		// The controller has not handled the current spec yet.
		return statePending, synced
	}
	return stateSynced, synced
}

// newDetailView describes a managed resource in full.
func newDetailView(provider string, u unstructured.Unstructured) detailView {
	declared, _, _ := unstructured.NestedMap(u.Object, "spec", "forProvider")
	observed, _, _ := unstructured.NestedMap(u.Object, "status", "atProvider")
	return detailView{
		resourceView: newResourceView(provider, u),
		DiscoveredBy: u.GetLabels()[api.LabelDiscoveredBy],
		Conditions:   inventory.Conditions(u), Fields: compare(declared, observed),
	}
}

// compare lists the fields of both sides by name, with the comparison that the controller uses to detect drift.
func compare(declared, observed map[string]any) []fieldView {
	names := slices.Concat(slices.Collect(maps.Keys(declared)), slices.Collect(maps.Keys(observed)))
	slices.Sort(names)
	changed := engine.ChangedFields(declared, observed)
	fields := []fieldView{}
	for _, name := range slices.Compact(names) {
		d, isDeclared := declared[name]
		o, isObserved := observed[name]
		f := fieldView{Name: name, State: fieldSame, Declared: d, Observed: o}
		switch {
		case !isDeclared:
			f.State = fieldUnmanaged
		case !isObserved:
			f.State = fieldUnobserved
		case slices.Contains(changed, name):
			f.State = fieldDifferent
		}
		fields = append(fields, f)
	}
	return fields
}
