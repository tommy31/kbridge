// Package api defines the contract shared by the manifest generator and the controller.
package api

import (
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Group and Version identify the kbridge API.
const (
	Group   = "kbridge.io"
	Version = "v1alpha1"
)

// These names identify the ProviderConfig kind.
const (
	ProviderConfigKind   = "ProviderConfig"
	ProviderConfigPlural = "providerconfigs"
)

// This finalizer and these annotations belong to kbridge.
const (
	// Finalizer keeps a managed resource until its external object is deleted or orphaned.
	Finalizer = "kbridge.io/finalizer"
	// AnnotationExternalName holds the identifier of the external object.
	AnnotationExternalName = "kbridge.io/external-name"
	// AnnotationAdopt lists the spec.forProvider fields, separated by commas, that identify an existing external object:
	// kbridge takes over the one object whose fields equal those of the spec, instead of creating another.
	AnnotationAdopt = "kbridge.io/adopt"
	// AnnotationCreatePending lets the controller recognise an object it created when a crash prevented recording its name.
	AnnotationCreatePending = "kbridge.io/external-create-pending"
	// AnnotationAllowExport is the opt-in of a Secret owner: without it, no managed resource can export the Secret.
	AnnotationAllowExport = "kbridge.io/allow-export"
	// AnnotationDependsOn lists, on any resource of the map, what it needs and the map cannot find by itself: names as "name",
	// "namespace/name" or either with ":port", separated by commas.
	AnnotationDependsOn = "kbridge.io/depends-on"
	// AnnotationCategory gives, on a ProviderConfig, the category of its provider in the interface.
	AnnotationCategory = "kbridge.io/category"
	// AnnotationProbe gives, on an Ingress, the path that the map asks to measure its routes, or "false" to ask nothing.
	AnnotationProbe = "kbridge.io/probe"
	// AnnotationDisplayName gives, on a ProviderConfig, the name of the device that its endpoint reaches.
	AnnotationDisplayName = "kbridge.io/display-name"
	// LabelDiscoveredBy names the ProviderConfig whose discovery created a managed resource.
	LabelDiscoveredBy = "kbridge.io/discovered-by"
	// AnnotationDiscoveryHash records the discovery settings a discovery workload runs with.
	AnnotationDiscoveryHash = "kbridge.io/discovery-hash"
	// ConditionDiscovered tells, on a ProviderConfig, how its last discovery pass ended.
	ConditionDiscovered = "Discovered"
)

// A ProviderConfig runs its discovery in one of these modes.
const (
	// DiscoveryOnce runs one Job, again only when the discovery settings change.
	DiscoveryOnce = "Once"
	// DiscoveryContinuous runs a Deployment that looks for new external objects at every interval.
	DiscoveryContinuous = "Continuous"
)

// Discovery defaults keep the external objects safe: drift is reported, never reverted, and deletion leaves them in place.
const (
	DefaultDiscoveryInterval = 10 * time.Minute
	MinDiscoveryInterval     = time.Minute
	DefaultDiscoveryDrift    = "Alert"
)

// A managed resource follows one of these deletion policies.
const (
	DeletionDelete = "Delete"
	DeletionOrphan = "Orphan"
)

// A ProviderConfig takes its credentials from one of these sources.
const (
	SourceSecret      = "Secret"
	SourceWebIdentity = "WebIdentity"
	SourcePodIdentity = "PodIdentity"
)

// AllNamespaces is the allowedNamespaces entry that opens a ProviderConfig to every namespace.
const AllNamespaces = "*"

// ProviderConfigCRD names the CRD of the ProviderConfig kind.
const ProviderConfigCRD = ProviderConfigPlural + "." + Group

// ProviderConfigGVK identifies the ProviderConfig kind.
var ProviderConfigGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: ProviderConfigKind}

// ProviderConfigSpec selects the credentials and values that managed resources use.
type ProviderConfigSpec struct {
	Provider          string          `json:"provider"`
	AllowedNamespaces []string        `json:"allowedNamespaces"`
	Credentials       CredentialsSpec `json:"credentials"`
	// Endpoint is the base URL of a self-hosted provider, whose address no descriptor can know.
	Endpoint string `json:"endpoint,omitempty"`
	// InsecureSkipTLSVerify accepts the self-signed certificate of a self-hosted provider.
	InsecureSkipTLSVerify bool              `json:"insecureSkipTLSVerify,omitempty"`
	Values                map[string]string `json:"values,omitempty"`
	// Discovery creates a managed resource for each external object that exists.
	Discovery *DiscoverySpec `json:"discovery,omitempty"`
}

// DiscoverySpec says how and where the external objects of a ProviderConfig become managed resources.
type DiscoverySpec struct {
	Mode string `json:"mode"`
	// Namespace receives the managed resources; the ProviderConfig must allow it.
	Namespace string `json:"namespace"`
	// Resources lists the resource names of the provider to discover, such as virtual-machine; empty means all.
	Resources []string `json:"resources,omitempty"`
	// Interval separates two passes in Continuous mode.
	Interval       string `json:"interval,omitempty"`
	DriftPolicy    string `json:"driftPolicy,omitempty"`
	DeletionPolicy string `json:"deletionPolicy,omitempty"`
	// Exclude names the external objects that discovery leaves without a managed resource.
	Exclude []DiscoveryExclusion `json:"exclude,omitempty"`
}

// DiscoveryExclusion names external objects of one resource kind that discovery must leave alone.
type DiscoveryExclusion struct {
	// Resource is a resource name of the provider, such as virtual-machine.
	Resource string `json:"resource"`
	// ExternalNames are the identifiers of the objects, as kbridge.io/external-name records them.
	ExternalNames []string `json:"externalNames"`
}

// Excludes reports whether discovery must leave the external object id of the named resource alone.
func (d DiscoverySpec) Excludes(resource, id string) bool {
	return slices.ContainsFunc(d.Exclude, func(e DiscoveryExclusion) bool {
		return e.Resource == resource && slices.Contains(e.ExternalNames, id)
	})
}

// IntervalOrDefault returns the interval between two passes; an invalid value is rejected by the CRD schema.
func (d DiscoverySpec) IntervalOrDefault() time.Duration {
	if v, err := time.ParseDuration(d.Interval); err == nil && v >= MinDiscoveryInterval {
		return v
	}
	return DefaultDiscoveryInterval
}

// DriftPolicyOrDefault returns the drift policy of the discovered resources.
func (d DiscoverySpec) DriftPolicyOrDefault() string {
	if d.DriftPolicy != "" {
		return d.DriftPolicy
	}
	return DefaultDiscoveryDrift
}

// DeletionPolicyOrDefault returns the deletion policy of the discovered resources, Orphan unless set.
func (d DiscoverySpec) DeletionPolicyOrDefault() string {
	if d.DeletionPolicy != "" {
		return d.DeletionPolicy
	}
	return DeletionOrphan
}

// Includes reports whether discovery covers the named resource of the provider.
func (d DiscoverySpec) Includes(resource string) bool {
	return len(d.Resources) == 0 || slices.Contains(d.Resources, resource)
}

// CredentialsSpec says where the credentials of a ProviderConfig come from.
type CredentialsSpec struct {
	Source        string     `json:"source"`
	SecretRef     *SecretRef `json:"secretRef,omitempty"`
	AssumeRoleARN string     `json:"assumeRoleARN,omitempty"`
	STSRegion     string     `json:"stsRegion,omitempty"`
}

// SecretRef names a Secret in the controller namespace.
type SecretRef struct {
	Name string `json:"name"`
}

// Allows reports whether managed resources of namespace may use the ProviderConfig.
func (s ProviderConfigSpec) Allows(namespace string) bool {
	return slices.Contains(s.AllowedNamespaces, AllNamespaces) || slices.Contains(s.AllowedNamespaces, namespace)
}

// CRDName returns the name of the CRD that serves kind in group.
func CRDName(kind, group string) string {
	return Plural(kind) + "." + group
}

// Plural returns the lowercase English plural of a kind, as used in resource paths.
func Plural(kind string) string {
	l := strings.ToLower(kind)
	switch {
	case strings.HasSuffix(l, "s"), strings.HasSuffix(l, "x"), strings.HasSuffix(l, "z"),
		strings.HasSuffix(l, "ch"), strings.HasSuffix(l, "sh"):
		return l + "es"
	case len(l) > 1 && strings.HasSuffix(l, "y") && !strings.ContainsRune("aeiou", rune(l[len(l)-2])):
		return l[:len(l)-1] + "ies"
	}
	return l + "s"
}
