package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// DiscoverOptions configures discovery passes over one ProviderConfig.
type DiscoverOptions struct {
	// Namespace holds the credential Secrets.
	Namespace string
	// ProviderConfig names the ProviderConfig whose external objects are discovered.
	ProviderConfig string
	// TargetNamespace overrides the namespace that spec.discovery of the ProviderConfig gives.
	TargetNamespace string
	// Apply creates the managed resources; without it, a pass only returns them.
	Apply bool
	// Transport sends the provider API requests.
	Transport http.RoundTripper
	// InsecureTransport sends the requests of a ProviderConfig that accepts any certificate.
	InsecureTransport http.RoundTripper
}

// Discoverer creates a managed resource for each external object of a ProviderConfig that has none.
type Discoverer struct {
	client client.Client
	set    *descriptor.Set
	engine *engine.Engine
	creds  *credentialStore
	opts   DiscoverOptions
}

// DiscoveryResult is the outcome of one pass.
type DiscoveryResult struct {
	// Objects are the managed resources created, or that would be without Apply.
	Objects []*unstructured.Unstructured
	// Managed counts the external objects that already have a managed resource.
	Managed int
	// Errors lists the objects that could not be taken over, and why; the others were.
	Errors []error
	// Interval is the time to wait before the next pass in Continuous mode.
	Interval time.Duration
}

// NewDiscoverer returns a discoverer that reads and writes through c, which must not be cached.
func NewDiscoverer(c client.Client, set *descriptor.Set, opts DiscoverOptions) (*Discoverer, error) {
	if opts.Namespace == "" || opts.ProviderConfig == "" || opts.Transport == nil || opts.InsecureTransport == nil {
		return nil, errors.New("discovery options need a namespace, a ProviderConfig and both transports")
	}
	return &Discoverer{
		client: c, set: set, opts: opts,
		engine: engine.New(opts.Transport, opts.InsecureTransport),
		// A pass reads the Secret once per resource kind; a short cache is enough.
		creds: newCredentialStore(c, opts.Namespace, time.Minute),
	}, nil
}

// Pass runs discovery once for every enabled resource of the provider that describes one.
func (d *Discoverer) Pass(ctx context.Context) (DiscoveryResult, error) {
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	if err := d.client.Get(ctx, client.ObjectKey{Name: d.opts.ProviderConfig}, pc); err != nil {
		return DiscoveryResult{}, fmt.Errorf("ProviderConfig %q: %w", d.opts.ProviderConfig, err)
	}
	spec, err := providerConfigSpec(pc)
	if err != nil {
		return DiscoveryResult{}, err
	}
	settings, err := d.settings(spec)
	if err != nil {
		return DiscoveryResult{}, err
	}
	res := DiscoveryResult{Interval: settings.IntervalOrDefault()}
	resources, err := d.resources(spec.Provider, settings)
	if err != nil {
		return res, err
	}
	for _, r := range resources {
		d.discover(ctx, r, spec, settings, &res)
	}
	return res, nil
}

// settings returns the discovery settings of the ProviderConfig, with the target namespace of the options on top.
func (d *Discoverer) settings(spec api.ProviderConfigSpec) (api.DiscoverySpec, error) {
	var s api.DiscoverySpec
	if spec.Discovery != nil {
		s = *spec.Discovery
	}
	if d.opts.TargetNamespace != "" {
		s.Namespace = d.opts.TargetNamespace
	}
	if s.Namespace == "" {
		return s, fmt.Errorf("ProviderConfig %q sets no discovery.namespace; give one with --target-namespace", d.opts.ProviderConfig)
	}
	return s, nil
}

// resources returns the enabled resources to discover; a name that matches none is an error, as a typo would be.
func (d *Discoverer) resources(provider string, s api.DiscoverySpec) ([]*descriptor.Resource, error) {
	var out []*descriptor.Resource
	for _, r := range d.set.Resources {
		if r.Spec.Provider == provider && r.Spec.Discovery != nil && s.Includes(r.Metadata.Name) {
			out = append(out, r)
		}
	}
	var unknown []string
	for _, name := range s.Resources {
		if !slices.ContainsFunc(out, func(r *descriptor.Resource) bool { return r.Metadata.Name == name }) {
			unknown = append(unknown, provider+"/"+name)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("discovery.resources: %s is not enabled or describes no discovery", strings.Join(unknown, ", "))
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no enabled resource of provider %q describes a discovery", provider)
	}
	return out, nil
}

// discover takes over the external objects of one resource kind that no managed resource names yet.
func (d *Discoverer) discover(ctx context.Context, r *descriptor.Resource, spec api.ProviderConfigSpec, s api.DiscoverySpec, res *DiscoveryResult) {
	fail := func(err error) { res.Errors = append(res.Errors, fmt.Errorf("%s: %w", r.Key(), err)) }
	call, _, err := connect(ctx, d.client, d.creds, r, d.opts.ProviderConfig, s.Namespace)
	if err != nil {
		fail(err)
		return
	}
	call.Vars = descriptor.Vars{Config: spec.Values}
	found, err := d.engine.Discover(ctx, call)
	if err != nil {
		fail(err)
		return
	}
	gvk := schema.GroupVersionKind{Group: r.Spec.CRD.Group, Version: r.Spec.CRD.Version, Kind: r.Spec.CRD.Kind}
	// The managed resources are listed after the external objects, so that one created in between is known.
	known, err := d.existing(ctx, gvk, call, s.Namespace)
	if err != nil {
		fail(err)
		return
	}
	for _, f := range found {
		switch {
		case f.Err != nil:
			fail(f.Err)
			continue
		case known.ids[f.ID]:
			res.Managed++
			continue
		case known.pending != "":
			fail(fmt.Errorf("external object %s: %s is being created and may be this object; the next pass tells", f.ID, known.pending))
			continue
		}
		obj, err := d.object(gvk, f, s)
		if err == nil && known.names[obj.GetName()] {
			err = fmt.Errorf("external object %s: %s/%s already exists for another object; give it another name", f.ID, s.Namespace, obj.GetName())
		}
		if err == nil {
			err = d.create(ctx, obj)
		}
		switch {
		case apierrors.IsAlreadyExists(err):
			// Another pass took it over in the meantime.
			res.Managed++
		case err != nil:
			fail(err)
		default:
			known.names[obj.GetName()] = true
			res.Objects = append(res.Objects, obj)
		}
	}
}

// knownObjects are the managed resources of one kind that exist: their external names, and their names in the target namespace.
type knownObjects struct {
	ids   map[string]bool
	names map[string]bool
	// pending names a resource whose create is not recorded yet, and whose external name cannot be known before.
	pending string
}

// existing lists the managed resources of a kind in every namespace, because one may already take over an object from elsewhere.
func (d *Discoverer) existing(ctx context.Context, gvk schema.GroupVersionKind, call engine.Call, namespace string) (knownObjects, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
	if err := d.client.List(ctx, list); err != nil {
		return knownObjects{}, fmt.Errorf("list %s: %w", gvk.Kind, err)
	}
	k := knownObjects{ids: map[string]bool{}, names: map[string]bool{}}
	for i := range list.Items {
		o := &list.Items[i]
		m := managed{obj: o}
		if m.providerConfigRef() == d.opts.ProviderConfig {
			if id := claimedID(ctx, m, call); id != "" {
				k.ids[id] = true
			} else if m.createPending() {
				k.pending = m.key().String()
			}
		}
		if o.GetNamespace() == namespace {
			k.names[o.GetName()] = true
		}
	}
	return k, nil
}

// claimedID returns the external name of a managed resource, derived from its spec while a create has not recorded it.
func claimedID(ctx context.Context, m managed, call engine.Call) string {
	if id := m.externalName(); id != "" {
		return id
	}
	spec, err := m.forProvider()
	if err != nil {
		return ""
	}
	call.Vars = m.vars(spec, call.Vars.Config)
	// An identifier that the API assigns does not derive from the spec, which is the error here.
	id, err := engine.ExternalName(ctx, call)
	if err != nil {
		return ""
	}
	return id
}

// object builds the managed resource that takes over a discovered object as it is.
func (d *Discoverer) object(gvk schema.GroupVersionKind, f engine.Discovered, s api.DiscoverySpec) (*unstructured.Unstructured, error) {
	name := resourceName(f.Name)
	if name == "" {
		return nil, fmt.Errorf("external object %s: %q gives no valid resource name", f.ID, f.Name)
	}
	obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"providerConfigRef": d.opts.ProviderConfig,
		"driftPolicy":       s.DriftPolicyOrDefault(),
		"deletionPolicy":    s.DeletionPolicyOrDefault(),
		"forProvider":       f.ForProvider,
	}}}
	obj.SetGroupVersionKind(gvk)
	obj.SetNamespace(s.Namespace)
	obj.SetName(name)
	obj.SetAnnotations(map[string]string{api.AnnotationExternalName: f.ID})
	if len(validation.IsValidLabelValue(d.opts.ProviderConfig)) == 0 {
		obj.SetLabels(map[string]string{api.LabelDiscoveredBy: d.opts.ProviderConfig})
	}
	return obj, nil
}

// create sends the managed resource when the pass applies.
func (d *Discoverer) create(ctx context.Context, obj *unstructured.Unstructured) error {
	if !d.opts.Apply {
		return nil
	}
	if err := d.client.Create(ctx, obj); err != nil {
		if apierrors.IsAlreadyExists(err) {
			return err
		}
		return fmt.Errorf("create %s/%s: %w", obj.GetNamespace(), obj.GetName(), err)
	}
	slog.InfoContext(ctx, "discovered", "kind", obj.GetKind(), "namespace", obj.GetNamespace(), "name", obj.GetName(),
		"externalName", obj.GetAnnotations()[api.AnnotationExternalName], "providerConfig", d.opts.ProviderConfig)
	return nil
}

// invalidNameChars are the characters that a resource name cannot hold.
var invalidNameChars = regexp.MustCompile(`[^a-z0-9.-]+`)

// resourceName turns a proposed name into a DNS subdomain, the shape of a resource name, or "" when nothing is left.
func resourceName(s string) string {
	s = invalidNameChars.ReplaceAllString(strings.ToLower(s), "-")
	if len(s) > validation.DNS1123SubdomainMaxLength {
		s = s[:validation.DNS1123SubdomainMaxLength]
	}
	s = strings.Trim(s, "-.")
	if len(validation.IsDNS1123Subdomain(s)) > 0 {
		return ""
	}
	return s
}
