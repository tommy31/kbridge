// Package api defines the contract shared by the manifest generator and the controller.
package api

import (
	"slices"
	"strings"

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
	// AnnotationCreatePending lets the controller recognise an object it created when a crash prevented recording its name.
	AnnotationCreatePending = "kbridge.io/external-create-pending"
	// AnnotationAllowExport is the opt-in of a Secret owner: without it, no managed resource can export the Secret.
	AnnotationAllowExport = "kbridge.io/allow-export"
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
