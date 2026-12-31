// Package discovery takes over the external objects of a ProviderConfig as managed resources, and runs that as the
// discover command or as the Job and Deployment of the ProviderConfig.
package discovery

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
	"kbridge/internal/managedobj"
	"kbridge/internal/outbound"
	"kbridge/internal/providerconfig"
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
	client   client.Client
	set      *descriptor.Set
	engine   *engine.Engine
	resolver *providerconfig.Resolver
	opts     DiscoverOptions
}

// Result is the outcome of one pass.
type Result struct {
	// Objects are the managed resources created, or that would be without Apply.
	Objects []*unstructured.Unstructured
	// Managed counts the external objects that already have a managed resource.
	Managed int
	// Excluded counts the external objects that spec.discovery.exclude leaves alone.
	Excluded int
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
		engine: engine.New(outbound.New(opts.Transport, opts.InsecureTransport)),
		// A pass reads the Secret once per resource kind; a short cache is enough.
		resolver: providerconfig.NewResolver(c, c, opts.Namespace, time.Minute),
	}, nil
}

// Pass runs discovery once for every enabled resource of the provider that describes one.
// A pass that applies records how it ended in the Discovered condition of the ProviderConfig.
func (d *Discoverer) Pass(ctx context.Context) (Result, error) {
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	if err := d.client.Get(ctx, client.ObjectKey{Name: d.opts.ProviderConfig}, pc); err != nil {
		return Result{}, fmt.Errorf("ProviderConfig %q: %w", d.opts.ProviderConfig, err)
	}
	res, err := d.pass(ctx, pc)
	if !d.opts.Apply {
		return res, err
	}
	ok, reason, message := outcome(res, err)
	if serr := setDiscovered(ctx, d.client, pc, ok, reason, message); serr != nil {
		err = errors.Join(err, serr)
	}
	return res, err
}

// pass discovers the resources that the settings of the ProviderConfig select.
func (d *Discoverer) pass(ctx context.Context, pc *unstructured.Unstructured) (Result, error) {
	spec, err := providerconfig.Spec(pc)
	if err != nil {
		return Result{}, err
	}
	settings, err := d.settings(spec)
	if err != nil {
		return Result{}, err
	}
	res := Result{Interval: settings.IntervalOrDefault()}
	resources, err := d.resources(spec.Provider, settings)
	if err != nil {
		return res, err
	}
	for _, r := range resources {
		d.discover(ctx, r, spec, settings, &res)
	}
	return res, nil
}

// Reasons of the Discovered condition of a ProviderConfig.
const (
	reasonDiscoveryComplete    = "Complete"
	reasonDiscoveryIncomplete  = "Incomplete"
	reasonDiscoveryFailed      = "Failed"
	reasonDiscoveryUnavailable = "WorkloadUnavailable"
)

// outcome turns the result of a pass into the Discovered condition: true only when no external object was left out by an error.
func outcome(res Result, err error) (ok bool, reason, message string) {
	counts := fmt.Sprintf("%d created, %d already managed, %d excluded", len(res.Objects), res.Managed, res.Excluded)
	switch {
	case err != nil:
		return false, reasonDiscoveryFailed, err.Error()
	case len(res.Errors) > 0:
		return false, reasonDiscoveryIncomplete, fmt.Sprintf("%d not taken over, %s; first error: %s", len(res.Errors), counts, res.Errors[0])
	}
	return true, reasonDiscoveryComplete, counts
}

// setDiscovered writes the Discovered condition of a ProviderConfig, which is how an operator sees a discovery that does not work.
func setDiscovered(ctx context.Context, c client.Client, pc *unstructured.Unstructured, ok bool, reason, message string) error {
	base := pc.DeepCopy()
	if err := providerconfig.SetCondition(pc, api.ConditionDiscovered, ok, reason, message); err != nil {
		return fmt.Errorf("ProviderConfig %q: %w", pc.GetName(), err)
	}
	if err := c.Status().Patch(ctx, pc, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("record the discovery of ProviderConfig %q: %w", pc.GetName(), err)
	}
	return nil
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
func (d *Discoverer) discover(ctx context.Context, r *descriptor.Resource, spec api.ProviderConfigSpec, s api.DiscoverySpec, res *Result) {
	fail := func(err error) { res.Errors = append(res.Errors, fmt.Errorf("%s: %w", r.Key(), err)) }
	resolved, err := d.resolver.Resolve(ctx, r, d.opts.ProviderConfig, s.Namespace)
	if err != nil {
		fail(err)
		return
	}
	call := resolved.Call
	call.Vars = descriptor.Vars{Config: spec.Values}
	listed, err := d.engine.List(ctx, call)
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
	waiting := 0
	for _, l := range listed {
		switch {
		case l.Err != nil:
			fail(l.Err)
		case known.ids[l.ID]:
			res.Managed++
		case s.Excludes(r.Metadata.Name, l.ID):
			res.Excluded++
		case known.pending != "":
			waiting++
		default:
			// Only an object that no resource names is read, so that a pass costs the listing calls once every object is managed.
			if err := d.takeOver(ctx, kindPass{gvk: gvk, call: call, settings: s, known: known}, l, res); err != nil {
				fail(err)
			}
		}
	}
	if waiting > 0 {
		fail(fmt.Errorf("%d external objects wait: %s started a create whose result is unknown, and may be one of them; "+
			"set %s on it or remove %s, then the next pass takes them over", waiting, known.pending, api.AnnotationExternalName, api.AnnotationCreatePending))
	}
}

// kindPass carries what a pass knows about one resource kind.
type kindPass struct {
	gvk      schema.GroupVersionKind
	call     engine.Call
	settings api.DiscoverySpec
	known    knownObjects
}

// takeOver reads one external object and creates its managed resource, unless the descriptor leaves the object out.
func (d *Discoverer) takeOver(ctx context.Context, k kindPass, l engine.Listed, res *Result) error {
	f, keep := d.engine.Describe(ctx, k.call, l)
	switch {
	case !keep:
		return nil
	case f.Err != nil:
		return f.Err
	}
	obj, err := d.object(k.gvk, f, k.settings)
	if err != nil {
		return err
	}
	if k.known.names[obj.GetName()] {
		return fmt.Errorf("external object %s: %s/%s already exists for another object; write its resource under another name, or add it to discovery.exclude",
			f.ID, k.settings.Namespace, obj.GetName())
	}
	switch err := d.create(ctx, obj); {
	case apierrors.IsAlreadyExists(err):
		// Another pass took it over in the meantime.
		res.Managed++
	case err != nil:
		return err
	default:
		k.known.names[obj.GetName()] = true
		res.Objects = append(res.Objects, obj)
	}
	return nil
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
		if managedobj.ProviderConfigRef(o) == d.opts.ProviderConfig {
			if id := claimedID(ctx, o, call); id != "" {
				k.ids[id] = true
			} else if managedobj.CreatePending(o) {
				k.pending = client.ObjectKeyFromObject(o).String()
			}
		}
		if o.GetNamespace() == namespace {
			k.names[o.GetName()] = true
		}
	}
	return k, nil
}

// claimedID returns the external name of a managed resource, derived from its spec while a create has not recorded it.
func claimedID(ctx context.Context, obj *unstructured.Unstructured, call engine.Call) string {
	if id := managedobj.ExternalName(obj); id != "" {
		return id
	}
	spec, err := managedobj.ForProvider(obj)
	if err != nil {
		return ""
	}
	call.Vars = managedobj.Vars(obj, spec, call.Vars.Config)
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
