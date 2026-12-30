// Package gen renders the CRDs and the RBAC that a descriptor set needs.
package gen

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

// Options says where the controller runs.
type Options struct {
	Namespace      string
	ServiceAccount string
}

// celReserved lists the words that Kubernetes CEL rules must escape as __word__.
var celReserved = []string{
	"true", "false", "null", "in", "as", "break", "const", "continue", "else", "for", "function",
	"if", "import", "let", "loop", "package", "namespace", "return", "var", "void", "while",
}

// ageColumn is the kubectl column shared by every generated kind.
var ageColumn = apiextv1.CustomResourceColumnDefinition{Name: "Age", Type: "date", JSONPath: ".metadata.creationTimestamp"}

// managedColumns are the kubectl columns of every managed resource.
var managedColumns = []apiextv1.CustomResourceColumnDefinition{
	{Name: "Ready", Type: "string", JSONPath: `.status.conditions[?(@.type=="Ready")].status`},
	{Name: "Synced", Type: "string", JSONPath: `.status.conditions[?(@.type=="Synced")].status`},
	{Name: "External-Name", Type: "string", JSONPath: `.metadata.annotations.kbridge\.io/external-name`},
	ageColumn,
}

// Manifests returns the objects to apply, CRDs first.
func Manifests(set *descriptor.Set, opts Options) ([]runtime.Object, error) {
	if opts.Namespace == "" || opts.ServiceAccount == "" {
		return nil, errors.New("namespace and service account are required")
	}
	objs := []runtime.Object{providerConfigCRD()}
	for _, r := range set.Resources {
		objs = append(objs, resourceCRD(r))
	}
	return append(objs, rbac(set, opts)...), nil
}

// Write renders objects as a YAML stream, without the fields the API server populates.
func Write(w io.Writer, objs []runtime.Object) error {
	for _, obj := range objs {
		raw, err := json.Marshal(obj)
		if err != nil {
			return err
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		delete(m, "status")
		if meta, ok := m["metadata"].(map[string]any); ok {
			delete(meta, "creationTimestamp")
		}
		out, err := yaml.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "---\n%s", out); err != nil {
			return err
		}
	}
	return nil
}

// labels marks a generated object as part of kbridge.
func labels(provider string) map[string]string {
	l := map[string]string{"app.kubernetes.io/part-of": "kbridge"}
	if provider != "" {
		l["kbridge.io/provider"] = provider
	}
	return l
}

// resourceCRD builds the namespaced CRD of one managed resource kind.
func resourceCRD(r *descriptor.Resource) *apiextv1.CustomResourceDefinition {
	c := r.Spec.CRD
	plural := api.Plural(c.Kind)
	forProvider := *c.Schema.DeepCopy()
	forProvider.XValidations = append(forProvider.XValidations, immutableRules(c.Immutable)...)
	for _, name := range r.Spec.SecretRefs {
		if forProvider.Properties == nil {
			forProvider.Properties = map[string]apiextv1.JSONSchemaProps{}
		}
		forProvider.Properties[name] = secretKeyRef()
	}
	return crd(crdSpec{
		group: c.Group, version: c.Version, kind: c.Kind, plural: plural,
		scope:   apiextv1.NamespaceScoped,
		schema:  managedSchema(forProvider, r.Spec.Discovery != nil),
		columns: managedColumns,
		labels:  labels(r.Spec.Provider),
	})
}

// managedSchema wraps the descriptor schema with the fields kbridge adds to every managed resource.
// Only a kind that discovery can describe takes the Follow policy.
func managedSchema(forProvider apiextv1.JSONSchemaProps, discoverable bool) apiextv1.JSONSchemaProps {
	policies := []string{string(descriptor.DriftReapply), string(descriptor.DriftAlert), string(descriptor.DriftIgnore)}
	if discoverable {
		policies = append(policies, string(descriptor.DriftFollow))
	}
	deletion := enum("What happens to the external object when this resource is deleted.", api.DeletionDelete, api.DeletionOrphan)
	deletion.Default = &apiextv1.JSON{Raw: []byte(strconv.Quote(api.DeletionDelete))}
	return object([]string{"spec"}, map[string]apiextv1.JSONSchemaProps{
		"spec": object([]string{"providerConfigRef", "forProvider"}, map[string]apiextv1.JSONSchemaProps{
			"providerConfigRef": {Type: "string", MinLength: ptr[int64](1), Description: "Name of the ProviderConfig that holds the credentials."},
			"forProvider":       forProvider,
			"driftPolicy":       enum("Overrides the drift policy of the descriptor.", policies...),
			"deletionPolicy":    deletion,
		}),
		"status": {Type: "object", XPreserveUnknownFields: ptr(true)},
	})
}

// secretKeyRef is the schema of a field that names a key of a Secret in the namespace of the resource.
func secretKeyRef() apiextv1.JSONSchemaProps {
	ref := object([]string{"name", "key"}, map[string]apiextv1.JSONSchemaProps{
		"name": {Type: "string", MinLength: ptr[int64](1), Description: "Name of the Secret, in the namespace of this resource."},
		"key":  {Type: "string", MinLength: ptr[int64](1), Description: "Key of the value in the Secret."},
	})
	ref.Description = "Secret key whose value kbridge sends to the API. The Secret must carry the annotation " +
		api.AnnotationAllowExport + `: "true".`
	return ref
}

// immutableRules forbids changing, adding or removing each field after creation.
func immutableRules(fields []string) apiextv1.ValidationRules {
	rules := make(apiextv1.ValidationRules, 0, len(fields))
	for _, f := range fields {
		ref := f
		if slices.Contains(celReserved, f) {
			ref = "__" + f + "__"
		}
		rules = append(rules, apiextv1.ValidationRule{
			Rule:    fmt.Sprintf("has(oldSelf.%[1]s) == has(self.%[1]s) && (!has(self.%[1]s) || self.%[1]s == oldSelf.%[1]s)", ref),
			Message: f + " is immutable",
		})
	}
	return rules
}

// providerConfigCRD builds the cluster-scoped ProviderConfig CRD.
func providerConfigCRD() *apiextv1.CustomResourceDefinition {
	credentials := object([]string{"source"}, map[string]apiextv1.JSONSchemaProps{
		"source":        enum("Where the credentials come from.", api.SourceSecret, api.SourceWebIdentity, api.SourcePodIdentity),
		"secretRef":     object([]string{"name"}, map[string]apiextv1.JSONSchemaProps{"name": {Type: "string", MinLength: ptr[int64](1)}}),
		"assumeRoleARN": {Type: "string", Description: "AWS role assumed with the base credentials."},
		"stsRegion":     {Type: "string", Description: "Region of the AWS STS endpoint used by WebIdentity and assumeRoleARN."},
	})
	credentials.XValidations = apiextv1.ValidationRules{
		{Rule: "self.source != '" + api.SourceSecret + "' || has(self.secretRef)", Message: "secretRef is required when source is " + api.SourceSecret},
		{Rule: "!(self.source == '" + api.SourceWebIdentity + "' || has(self.assumeRoleARN)) || has(self.stsRegion)", Message: "stsRegion is required for " + api.SourceWebIdentity + " and assumeRoleARN"},
	}
	schema := object([]string{"spec"}, map[string]apiextv1.JSONSchemaProps{
		"spec": object([]string{"provider", "allowedNamespaces", "credentials"}, map[string]apiextv1.JSONSchemaProps{
			"provider": {Type: "string", MinLength: ptr[int64](1)},
			// The limits bound the cost of the validation rule on spec, which the API server refuses otherwise.
			"allowedNamespaces": {Type: "array", MinItems: ptr[int64](1), MaxItems: ptr[int64](1024), Description: `Namespaces allowed to use this ProviderConfig; "*" allows all.`,
				Items: &apiextv1.JSONSchemaPropsOrArray{Schema: &apiextv1.JSONSchemaProps{Type: "string", MaxLength: ptr[int64](63)}}},
			"credentials": credentials,
			"endpoint": {Type: "string", Pattern: `^https://[^/?#\s]+(/[^?#\s]*[^/?#\s])?$`,
				Description: "Base URL of the API, for a provider whose descriptor is self-hosted. HTTPS, without query or final slash."},
			"insecureSkipTLSVerify": {Type: "boolean",
				Description: "Accepts any certificate from the API. Only for a self-hosted provider: whoever intercepts the connection can then read the credentials."},
			"values": {Type: "object", Description: "Values exposed to descriptor expressions as config.",
				AdditionalProperties: &apiextv1.JSONSchemaPropsOrBool{Allows: true, Schema: &apiextv1.JSONSchemaProps{Type: "string"}}},
			"discovery": discoverySchema(),
		}),
		// The Discovered condition tells how the last discovery pass ended.
		"status": {Type: "object", XPreserveUnknownFields: ptr(true)},
	})
	schema.Properties["spec"] = withRules(schema.Properties["spec"], apiextv1.ValidationRules{{
		Rule:    "!has(self.discovery) || self.allowedNamespaces.exists(n, n == '" + api.AllNamespaces + "' || n == self.discovery.namespace)",
		Message: "discovery.namespace must be one of allowedNamespaces",
	}})
	return crd(crdSpec{
		group: api.Group, version: api.Version, kind: api.ProviderConfigKind, plural: api.ProviderConfigPlural,
		scope:  apiextv1.ClusterScoped,
		schema: schema,
		columns: []apiextv1.CustomResourceColumnDefinition{
			{Name: "Provider", Type: "string", JSONPath: ".spec.provider"},
			{Name: "Discovered", Type: "string", JSONPath: `.status.conditions[?(@.type=="` + api.ConditionDiscovered + `")].status`},
			ageColumn,
		},
		labels: labels(""),
	})
}

// discoverySchema describes how the external objects of a ProviderConfig become managed resources.
func discoverySchema() apiextv1.JSONSchemaProps {
	s := object([]string{"mode", "namespace"}, map[string]apiextv1.JSONSchemaProps{
		"mode": enum("Once runs a Job, again when these settings change; Continuous runs a Deployment that looks for new objects at every interval.",
			api.DiscoveryOnce, api.DiscoveryContinuous),
		"namespace": {Type: "string", MaxLength: ptr[int64](63), Pattern: `^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`,
			Description: "Namespace of the managed resources that discovery creates. It must be one of allowedNamespaces."},
		"resources": {Type: "array", Description: "Resource names of the provider to discover, such as virtual-machine; empty means every resource that describes a discovery.",
			Items: &apiextv1.JSONSchemaPropsOrArray{Schema: &apiextv1.JSONSchemaProps{Type: "string", MinLength: ptr[int64](1)}}},
		"interval": {Type: "string", MaxLength: ptr[int64](32), Pattern: `^([0-9]+(\.[0-9]+)?(ns|us|ms|s|m|h))+$`,
			Description: "Time between two passes in Continuous mode, such as 10m; at least 1m. Default 10m."},
		"driftPolicy": enum("Drift policy of the managed resources that discovery creates. Default "+api.DefaultDiscoveryDrift+".",
			string(descriptor.DriftReapply), string(descriptor.DriftAlert), string(descriptor.DriftIgnore), string(descriptor.DriftFollow)),
		"deletionPolicy": enum("Deletion policy of the managed resources that discovery creates. Default "+api.DeletionOrphan+", which never deletes a discovered object.",
			api.DeletionDelete, api.DeletionOrphan),
		"exclude": {Type: "array", MaxItems: ptr[int64](64), Description: "External objects that discovery leaves without a managed resource.",
			Items: &apiextv1.JSONSchemaPropsOrArray{Schema: ptr(object([]string{"resource", "externalNames"}, map[string]apiextv1.JSONSchemaProps{
				"resource": {Type: "string", MinLength: ptr[int64](1), Description: "Resource name of the provider, such as virtual-machine."},
				"externalNames": {Type: "array", MinItems: ptr[int64](1), Description: "Identifiers of the objects, as the kbridge.io/external-name annotation records them.",
					Items: &apiextv1.JSONSchemaPropsOrArray{Schema: &apiextv1.JSONSchemaProps{Type: "string", MinLength: ptr[int64](1)}}},
			}))}},
	})
	s.XValidations = apiextv1.ValidationRules{
		{Rule: "!has(self.interval) || duration(self.interval) >= duration('1m')", Message: "interval must be at least 1m"},
		{Rule: "!has(self.driftPolicy) || self.driftPolicy != '" + string(descriptor.DriftFollow) + "' || self.mode == '" + api.DiscoveryContinuous + "'",
			Message: "driftPolicy " + string(descriptor.DriftFollow) + " needs mode " + api.DiscoveryContinuous},
	}
	s.Description = "Creates a managed resource for each external object that exists and has none yet."
	return s
}

// withRules adds CEL validation rules to a schema.
func withRules(s apiextv1.JSONSchemaProps, rules apiextv1.ValidationRules) apiextv1.JSONSchemaProps {
	s.XValidations = append(s.XValidations, rules...)
	return s
}

// crdSpec gathers what differs between generated CRDs.
type crdSpec struct {
	group, version, kind, plural string
	scope                        apiextv1.ResourceScope
	schema                       apiextv1.JSONSchemaProps
	columns                      []apiextv1.CustomResourceColumnDefinition
	labels                       map[string]string
}

// crd builds a single-version CRD with a status subresource.
func crd(s crdSpec) *apiextv1.CustomResourceDefinition {
	return &apiextv1.CustomResourceDefinition{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition"},
		ObjectMeta: metav1.ObjectMeta{Name: s.plural + "." + s.group, Labels: s.labels},
		Spec: apiextv1.CustomResourceDefinitionSpec{
			Group: s.group,
			Names: apiextv1.CustomResourceDefinitionNames{
				Kind: s.kind, ListKind: s.kind + "List", Plural: s.plural, Singular: strings.ToLower(s.kind), Categories: []string{"kbridge"},
			},
			Scope: s.scope,
			Versions: []apiextv1.CustomResourceDefinitionVersion{{
				Name: s.version, Served: true, Storage: true,
				Schema:                   &apiextv1.CustomResourceValidation{OpenAPIV3Schema: &s.schema},
				Subresources:             &apiextv1.CustomResourceSubresources{Status: &apiextv1.CustomResourceSubresourceStatus{}},
				AdditionalPrinterColumns: s.columns,
			}},
		},
	}
}

// object builds an object schema.
func object(required []string, props map[string]apiextv1.JSONSchemaProps) apiextv1.JSONSchemaProps {
	return apiextv1.JSONSchemaProps{Type: "object", Required: required, Properties: props}
}

// enum builds a string schema restricted to values.
func enum(description string, values ...string) apiextv1.JSONSchemaProps {
	p := apiextv1.JSONSchemaProps{Type: "string", Description: description}
	for _, v := range values {
		p.Enum = append(p.Enum, apiextv1.JSON{Raw: []byte(strconv.Quote(v))})
	}
	return p
}

// ptr returns a pointer to v.
func ptr[T any](v T) *T {
	return &v
}
