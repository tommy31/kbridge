// Package controller reconciles managed resources with their external objects.
package controller

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crcontroller "sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
	"kbridge/internal/outbound"
	"kbridge/internal/providerconfig"
)

// Options configures the controllers.
type Options struct {
	// Namespace holds the credential Secrets.
	Namespace string
	// Workers is the number of concurrent reconciles per resource kind.
	Workers int
	// Transport sends the provider API requests.
	Transport http.RoundTripper
	// InsecureTransport sends the requests of the ProviderConfigs that accept any certificate.
	InsecureTransport http.RoundTripper
	// CredentialsTTL bounds how long resolved credentials are reused.
	CredentialsTTL time.Duration
}

// relevantChange ignores the status writes of kbridge, which would otherwise cause a new reconcile after each one.
var relevantChange = predicate.Or(
	predicate.GenerationChangedPredicate{},
	predicate.AnnotationChangedPredicate{},
	predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		return !e.ObjectNew.GetDeletionTimestamp().Equal(e.ObjectOld.GetDeletionTimestamp())
	}},
)

// providerConfigChange keeps the creation of a ProviderConfig and the changes of its spec, which decide whether its
// resources can sync. Its status writes and its deletion fix nothing for them.
var providerConfigChange = predicate.Funcs{
	UpdateFunc: func(e event.UpdateEvent) bool { return e.ObjectNew.GetGeneration() != e.ObjectOld.GetGeneration() },
	DeleteFunc: func(event.DeleteEvent) bool { return false },
}

// Setup registers the metrics and one controller per enabled resource with mgr.
func Setup(mgr ctrl.Manager, set *descriptor.Set, opts Options) error {
	if opts.Namespace == "" || opts.Workers < 1 || opts.Transport == nil || opts.InsecureTransport == nil || opts.CredentialsTTL <= 0 {
		return errors.New("controller options need a namespace, workers, both transports and a credentials TTL")
	}
	sender := outbound.New(opts.Transport, opts.InsecureTransport)
	eng := engine.New(sender)
	drift := newDriftTracker()
	for _, c := range append(sender.Collectors(), drift.collectors()...) {
		if err := crmetrics.Registry.Register(c); err != nil {
			return fmt.Errorf("register metrics: %w", err)
		}
	}
	resolver := providerconfig.NewResolver(mgr.GetClient(), mgr.GetAPIReader(), opts.Namespace, opts.CredentialsTTL)
	providerConfigs := &unstructured.Unstructured{}
	providerConfigs.SetGroupVersionKind(api.ProviderConfigGVK)
	for _, res := range set.Resources {
		c := res.Spec.CRD
		r := &Reconciler{
			client: mgr.GetClient(), reader: mgr.GetAPIReader(), resource: res, engine: eng, providers: resolver, drift: drift,
			gvk:    schema.GroupVersionKind{Group: c.Group, Version: c.Version, Kind: c.Kind},
			events: mgr.GetEventRecorder("kbridge"),
		}
		err := ctrl.NewControllerManagedBy(mgr).
			For(r.newObject(), builder.WithPredicates(relevantChange)).
			Watches(providerConfigs, handler.EnqueueRequestsFromMapFunc(r.dependents), builder.WithPredicates(providerConfigChange)).
			Named(strings.ReplaceAll(res.Key(), "/", "-")).
			WithOptions(crcontroller.Options{
				MaxConcurrentReconciles: opts.Workers,
				RateLimiter:             workqueue.NewTypedItemExponentialFailureRateLimiter[reconcile.Request](time.Second, 15*time.Minute),
			}).
			Complete(r)
		if err != nil {
			return fmt.Errorf("controller %s: %w", res.Key(), err)
		}
	}
	return nil
}

// CheckCRDs makes an incomplete install fail at startup rather than at the first reconcile.
func CheckCRDs(ctx context.Context, reader client.Reader, set *descriptor.Set) error {
	want := map[string]string{api.ProviderConfigCRD: api.Version}
	for _, r := range set.Resources {
		c := r.Spec.CRD
		want[api.CRDName(c.Kind, c.Group)] = c.Version
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(want)) {
		var crd apiextv1.CustomResourceDefinition
		if err := reader.Get(ctx, client.ObjectKey{Name: name}, &crd); err != nil {
			errs = append(errs, fmt.Errorf("CRD %s: %w; install the output of kbridge gen", name, err))
			continue
		}
		served := slices.ContainsFunc(crd.Spec.Versions, func(v apiextv1.CustomResourceDefinitionVersion) bool {
			return v.Name == want[name] && v.Served
		})
		if !served {
			errs = append(errs, fmt.Errorf("CRD %s does not serve version %s", name, want[name]))
		}
	}
	return errors.Join(errs...)
}
