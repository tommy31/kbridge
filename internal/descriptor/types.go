// Package descriptor loads and validates the YAML documents that map custom resources to HTTP API calls.
package descriptor

import (
	"regexp"
	"slices"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// APIVersion is the only descriptor schema version this build understands.
const APIVersion = "kbridge.io/v1alpha1"

// A descriptor document is of one of these kinds.
const (
	KindProvider = "Provider"
	KindResource = "Resource"
)

// Header holds the identification fields common to every descriptor document.
type Header struct {
	APIVersion string   `json:"apiVersion"`
	Kind       string   `json:"kind"`
	Metadata   Metadata `json:"metadata"`
}

// Metadata names a descriptor document.
type Metadata struct {
	Name string `json:"name"`
}

// Encoding is the wire format of request and response bodies.
type Encoding string

// A provider encodes bodies in one of these formats.
const (
	EncodingJSON Encoding = "json"
	EncodingXML  Encoding = "xml"
)

// AuthType selects how requests are authenticated.
type AuthType string

// A provider authenticates with one of these schemes.
const (
	AuthBearer   AuthType = "bearer"
	AuthHeader   AuthType = "header"
	AuthBasic    AuthType = "basic"
	AuthAWSSigV4 AuthType = "awsSigV4"
)

// DriftPolicy decides what happens when the external object no longer matches the spec.
type DriftPolicy string

// A resource follows one of these drift policies.
const (
	DriftReapply DriftPolicy = "Reapply"
	DriftAlert   DriftPolicy = "Alert"
	DriftIgnore  DriftPolicy = "Ignore"
	// DriftFollow makes the external object the reference: discovery copies it into the spec, and nothing is sent.
	// A descriptor cannot set it, because only the resources of a Continuous discovery are followed.
	DriftFollow DriftPolicy = "Follow"
)

// Provider describes how to reach and authenticate against one external API.
type Provider struct {
	Header
	Spec ProviderSpec `json:"spec"`

	source string
}

// ProviderSpec holds the connection settings shared by every resource of a provider.
type ProviderSpec struct {
	// SelfHosted says that the ProviderConfig gives the address of the API, in place of endpoint and allowedHosts.
	SelfHosted   bool            `json:"selfHosted,omitempty"`
	Endpoint     string          `json:"endpoint,omitempty"`
	AllowedHosts []string        `json:"allowedHosts,omitempty"`
	Encoding     Encoding        `json:"encoding"`
	Auth         Auth            `json:"auth"`
	RateLimit    RateLimit       `json:"rateLimit"`
	Timeout      metav1.Duration `json:"timeout"`
	Retryable    []int           `json:"retryable,omitempty"`
	ContentMD5   bool            `json:"contentMD5,omitempty"`
	ErrorMessage *Expr           `json:"errorMessage,omitempty"`

	endpoint     *Template
	allowedHosts []*regexp.Regexp
}

// Auth selects the authentication scheme of a provider.
type Auth struct {
	Type   AuthType `json:"type"`
	Header string   `json:"header,omitempty"`
}

// RateLimit bounds the request rate of one set of credentials.
type RateLimit struct {
	RPS   float64 `json:"rps"`
	Burst int     `json:"burst"`
}

// Resource maps one custom resource kind to the API calls that manage its external object.
type Resource struct {
	Header
	Spec ResourceSpec `json:"spec"`

	source   string
	provider *Provider
	endpoint *Template
}

// ResourceSpec is the body of a Resource descriptor.
type ResourceSpec struct {
	Provider   string           `json:"provider"`
	CRD        CRD              `json:"crd"`
	Endpoint   string           `json:"endpoint,omitempty"`
	Params     map[string]*Expr `json:"params,omitempty"`
	Headers    map[string]*Expr `json:"headers,omitempty"`
	AuthParams map[string]*Expr `json:"authParams,omitempty"`
	// SecretRefs lists the forProvider fields whose value comes from a Kubernetes Secret, exposed as secrets.<field>.
	SecretRefs []string   `json:"secretRefs,omitempty"`
	Drift      Drift      `json:"drift"`
	Operations Operations `json:"operations"`
	// Discovery lists the external objects that exist, so that kbridge can create a managed resource for each.
	Discovery *Discovery `json:"discovery,omitempty"`
}

// CRD describes the custom resource generated for a Resource.
type CRD struct {
	Group     string                   `json:"group"`
	Version   string                   `json:"version"`
	Kind      string                   `json:"kind"`
	Immutable []string                 `json:"immutable,omitempty"`
	Schema    apiextv1.JSONSchemaProps `json:"schema"`
}

// Drift configures periodic drift detection.
type Drift struct {
	Interval metav1.Duration `json:"interval"`
	Policy   DriftPolicy     `json:"policy"`
}

// Operations lists the call sequence of each lifecycle action.
type Operations struct {
	Read   ReadOperation   `json:"read"`
	Create CreateOperation `json:"create"`
	Update *Operation      `json:"update,omitempty"`
	Delete Operation       `json:"delete"`
}

// Operation is an ordered list of HTTP calls.
type Operation struct {
	Steps []Step `json:"steps"`
}

// ReadOperation fetches the external object and projects it into the spec shape.
type ReadOperation struct {
	Steps   []Step `json:"steps"`
	Observe *Expr  `json:"observe"`
}

// CreateOperation creates the external object and yields its identifier.
type CreateOperation struct {
	Steps []Step `json:"steps"`
	ID    *Expr  `json:"id"`
}

// Discovery finds the external objects of a kind and describes the managed resource that takes each over.
type Discovery struct {
	// Endpoint replaces the resource endpoint for the listing calls, when listing needs another host, as S3 does.
	Endpoint string `json:"endpoint,omitempty"`
	// Scope runs the listing once per scope item, such as once per DNS zone; each item is the spec of its listing calls.
	Scope *DiscoveryScope `json:"scope,omitempty"`
	// Steps list the external objects; they read config, the step results and, with a scope, its item as spec, never id.
	Steps []Step `json:"steps"`
	// Items turns the step results into one map per object: the spec fields that the read operation needs.
	Items *Expr `json:"items"`
	// ID gives the external name of an item from spec; without it, the create id expression does.
	ID *Expr `json:"id,omitempty"`
	// ForProvider builds spec.forProvider from observed, the read projection of the item, or null to skip it.
	ForProvider *Expr `json:"forProvider"`
	// Name gives the name of the managed resource; without it, the external name does.
	Name *Expr `json:"name,omitempty"`

	endpoint *Template
}

// DiscoveryScope lists the scopes that the listing of a discovery runs in.
type DiscoveryScope struct {
	// Steps are optional: items may derive the scopes from config alone.
	Steps []Step `json:"steps,omitempty"`
	// Items gives one map per scope, the spec of the listing calls in that scope.
	Items *Expr `json:"items"`
}

// EndpointTemplate returns the parsed endpoint of the listing calls, or nil when they use the resource endpoint.
func (d *Discovery) EndpointTemplate() *Template { return d.endpoint }

// Step is one HTTP call of an operation.
type Step struct {
	Name     string           `json:"name,omitempty"`
	When     *Expr            `json:"when,omitempty"`
	Method   string           `json:"method"`
	Path     string           `json:"path"`
	Headers  map[string]*Expr `json:"headers,omitempty"`
	Body     *Expr            `json:"body,omitempty"`
	Accept   []int            `json:"accept,omitempty"`
	AbsentOn []int            `json:"absentOn,omitempty"`
	// Wait holds the step until the asynchronous work its call started is over.
	Wait *Wait `json:"wait,omitempty"`

	path *Template
}

// Wait polls a path until the asynchronous work a step started is over, as with the tasks of Proxmox VE.
type Wait struct {
	// When skips the wait for a response that started no asynchronous work.
	When *Expr `json:"when,omitempty"`
	// Params gives the placeholders that only the response of the step can fill, such as a task identifier.
	Params map[string]*Expr `json:"params,omitempty"`
	Path   string           `json:"path"`
	Done   *Expr            `json:"done"`
	Failed *Expr            `json:"failed,omitempty"`
	// Message builds the error of a failed wait from the last poll.
	Message  *Expr           `json:"message,omitempty"`
	Interval metav1.Duration `json:"interval"`
	Timeout  metav1.Duration `json:"timeout"`

	poll *Step
}

// HostAllowed reports whether host (with its port, if any) matches an allowed host pattern.
func (pv *Provider) HostAllowed(host string) bool {
	for _, re := range pv.Spec.allowedHosts {
		if re.MatchString(host) {
			return true
		}
	}
	return false
}

// Provider returns the provider the resource was validated against.
func (r *Resource) Provider() *Provider { return r.provider }

// Endpoint returns the base URL template of the resource.
func (r *Resource) Endpoint() *Template { return r.endpoint }

// Key returns the provider/name identifier of the resource.
func (r *Resource) Key() string { return r.Spec.Provider + "/" + r.Metadata.Name }

// ReadNeedsID reports whether reading requires the external name, without which the object cannot be looked up.
func (r *Resource) ReadNeedsID() bool {
	for _, s := range r.Spec.Operations.Read.Steps {
		if s.path == nil {
			continue
		}
		for _, name := range s.path.Params() {
			if p := r.Spec.Params[name]; name == "id" || (p != nil && p.uses("id")) {
				return true
			}
		}
	}
	return false
}

// SplitImmutable separates immutable fields, which no update can fix, from mutable ones.
func (r *Resource) SplitImmutable(fields []string) (immutable, mutable []string) {
	for _, f := range fields {
		if slices.Contains(r.Spec.CRD.Immutable, f) {
			immutable = append(immutable, f)
		} else {
			mutable = append(mutable, f)
		}
	}
	return immutable, mutable
}

// PathTemplate returns the parsed path of the step.
func (s *Step) PathTemplate() *Template { return s.path }

// Poll returns the request that reads the progress of the awaited work.
func (w *Wait) Poll() *Step { return w.poll }
