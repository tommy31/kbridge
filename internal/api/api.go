// Package api defines the kbridge contract shared by the manifest generator and the
// controller: the ProviderConfig type, the managed resource fields and the annotations
// kbridge owns.
package api

import (
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Core API group and version.
const (
	Group   = "kbridge.io"
	Version = "v1alpha1"
)

// ProviderConfig names.
const (
	ProviderConfigKind   = "ProviderConfig"
	ProviderConfigPlural = "providerconfigs"
)

// Metadata kbridge sets on managed resources.
const (
	// Finalizer keeps a managed resource until its external object is deleted or orphaned.
	Finalizer = "kbridge.io/finalizer"
	// AnnotationExternalName holds the identifier of the external object.
	AnnotationExternalName = "kbridge.io/external-name"
	// AnnotationCreatePending records that a create call started. It lets the controller
	// recognise an object it created when a crash prevented recording the external name.
	AnnotationCreatePending = "kbridge.io/external-create-pending"
	// AnnotationAllowExport, set to "true" on a Secret, lets kbridge send its values to an API.
	// The owner of the Secret opts in: creating a managed resource is not enough to export it.
	AnnotationAllowExport = "kbridge.io/allow-export"
)

// Deletion policies of a managed resource.
const (
	DeletionDelete = "Delete"
	DeletionOrphan = "Orphan"
)

// Credential sources of a ProviderConfig.
const (
	SourceSecret      = "Secret"
	SourceWebIdentity = "WebIdentity"
	SourcePodIdentity = "PodIdentity"
)

// AllNamespaces is the allowedNamespaces entry that opens a ProviderConfig to every namespace.
const AllNamespaces = "*"

// ProviderConfigGVK identifies the ProviderConfig kind.
var ProviderConfigGVK = schema.GroupVersionKind{Group: Group, Version: Version, Kind: ProviderConfigKind}

// ProviderConfigSpec selects the credentials and values that managed resources use.
type ProviderConfigSpec struct {
	Provider          string            `json:"provider"`
	AllowedNamespaces []string          `json:"allowedNamespaces"`
	Credentials       CredentialsSpec   `json:"credentials"`
	Values            map[string]string `json:"values,omitempty"`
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
