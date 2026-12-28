package controller

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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
	// Followed names the managed resources whose spec took the values of their external object, or would without Apply.
	Followed []string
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
		engine: engine.New(opts.Transport, opts.InsecureTransport),
		// A pass reads the Secret once per resource kind; a short cache is enough.
		creds: newCredentialStore(c, opts.Namespace, time.Minute),
	}, nil
}

// Pass runs discovery once for every enabled resource of the provider that describes one.
// A pass that applies records how it ended in the Discovered condition of the ProviderConfig.
func (d *Discoverer) Pass(ctx context.Context) (DiscoveryResult, error) {
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	if err := d.client.Get(ctx, client.ObjectKey{Name: d.opts.ProviderConfig}, pc); err != nil {
		return DiscoveryResult{}, fmt.Errorf("ProviderConfig %q: %w", d.opts.ProviderConfig, err)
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
func (d *Discoverer) pass(ctx context.Context, pc *unstructured.Unstructured) (DiscoveryResult, error) {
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

// Reasons of the Discovered condition of a ProviderConfig.
const (
	reasonDiscoveryComplete    = "Complete"
	reasonDiscoveryIncomplete  = "Incomplete"
	reasonDiscoveryFailed      = "Failed"
	reasonDiscoveryUnavailable = "WorkloadUnavailable"
)

// outcome turns the result of a pass into the Discovered condition: true only when no external object was left out by an error.
func outcome(res DiscoveryResult, err error) (ok bool, reason, message string) {
	counts := fmt.Sprintf("%d created, %d already managed, %d excluded", len(res.Objects), res.Managed, res.Excluded)
	if len(res.Followed) > 0 {
		counts += fmt.Sprintf(", %d followed", len(res.Followed))
	}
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
	m := managed{obj: pc}
	st, err := m.status()
	if err != nil {
		return fmt.Errorf("ProviderConfig %q: %w", pc.GetName(), err)
	}
	st.set(api.ConditionDiscovered, ok, reason, message)
	if err := m.setStatus(st); err != nil {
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
func (d *Discoverer) discover(ctx context.Context, r *descriptor.Resource, spec api.ProviderConfigSpec, s api.DiscoverySpec, res *DiscoveryResult) {
	fail := func(err error) { res.Errors = append(res.Errors, fmt.Errorf("%s: %w", r.Key(), err)) }
	call, _, err := connect(ctx, d.client, d.creds, r, d.opts.ProviderConfig, s.Namespace)
	if err != nil {
		fail(err)
		return
	}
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
	k := kindPass{gvk: gvk, call: call, settings: s, known: known}
	waiting := 0
	for _, l := range listed {
		switch {
		case l.Err != nil:
			fail(l.Err)
		case known.ids[l.ID]:
			res.Managed++
			if s.Excludes(r.Metadata.Name, l.ID) {
				continue
			}
			for _, m := range known.followers[l.ID] {
				if err := d.follow(ctx, k, l, m, res); err != nil {
					fail(fmt.Errorf("follow %s: %w", m.key(), err))
				}
			}
		case s.Excludes(r.Metadata.Name, l.ID):
			res.Excluded++
		case known.pending != "":
			waiting++
		default:
			// Only an object that no resource names, or that one follows, is read: the others cost the listing calls alone.
			if err := d.takeOver(ctx, k, l, res); err != nil {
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
func (d *Discoverer) takeOver(ctx context.Context, k kindPass, l engine.Listed, res *DiscoveryResult) error {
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

// follow copies an external object into the spec of a resource whose drift policy is Follow, fields added and removed included.
// Immutable fields keep their value: the API server refuses to change them, and the reconciler reports their drift.
func (d *Discoverer) follow(ctx context.Context, k kindPass, l engine.Listed, m managed, res *DiscoveryResult) error {
	f, keep := d.engine.Describe(ctx, k.call, l)
	switch {
	case !keep:
		// The object is gone, which the reconciler reports, or no longer fits the kind.
		return nil
	case f.Err != nil:
		return f.Err
	}
	changed, err := setFollowed(m, k.call.Resource.Spec.CRD.Immutable, f.ForProvider)
	if err != nil || !changed {
		return err
	}
	if d.opts.Apply {
		generation := m.obj.GetGeneration()
		// The update carries the version that was listed, so an edit made since then, such as another policy, refuses it.
		if err := d.client.Update(ctx, m.obj); apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
			slog.InfoContext(ctx, "resource changed during the pass; the next one follows it", "resource", m.key().String())
			return nil
		} else if err != nil {
			return err
		}
		if m.obj.GetGeneration() == generation {
			// The API server dropped the difference, such as a field that the schema does not know.
			return nil
		}
		slog.InfoContext(ctx, "followed", "kind", m.obj.GetKind(), "namespace", m.obj.GetNamespace(), "name", m.obj.GetName(), "externalName", l.ID)
	}
	res.Followed = append(res.Followed, m.key().String())
	return nil
}

// setFollowed replaces the forProvider of m with the observed one, immutable fields aside, and reports whether it changed.
func setFollowed(m managed, immutable []string, observed map[string]any) (bool, error) {
	current, err := m.forProvider()
	if err != nil {
		return false, err
	}
	next := maps.Clone(observed)
	for _, field := range immutable {
		delete(next, field)
		if v, ok := current[field]; ok {
			next[field] = v
		}
	}
	if engine.Equal(current, next) {
		return false, nil
	}
	return true, unstructured.SetNestedField(m.obj.Object, next, "spec", "forProvider")
}

// knownObjects are the managed resources of one kind that exist: their external names, and their names in the target namespace.
type knownObjects struct {
	ids   map[string]bool
	names map[string]bool
	// followers holds, by external name, the resources whose drift policy is Follow.
	followers map[string][]managed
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
	k := knownObjects{ids: map[string]bool{}, names: map[string]bool{}, followers: map[string][]managed{}}
	for i := range list.Items {
		o := &list.Items[i]
		m := managed{obj: o}
		if m.providerConfigRef() == d.opts.ProviderConfig {
			if id := claimedID(ctx, m, call); id != "" {
				k.ids[id] = true
				if m.driftPolicy(call.Resource) == descriptor.DriftFollow && m.externalName() != "" && o.GetDeletionTimestamp().IsZero() {
					k.followers[id] = append(k.followers[id], m)
				}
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
