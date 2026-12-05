// Package controller reconciles managed resources with their external objects, one
// controller per descriptor resource.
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
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crcontroller "sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// Options configures the controllers.
type Options struct {
	// Namespace holds the credential Secrets.
	Namespace string
	// Workers is the number of concurrent reconciles per resource kind.
	Workers int
	// Transport sends the provider API requests.
	Transport http.RoundTripper
	// CredentialsTTL bounds how long resolved credentials are reused.
	CredentialsTTL time.Duration
}

// relevantChange drops the update events kbridge causes by writing status, which would
// otherwise trigger an extra API read after every reconcile.
var relevantChange = predicate.Or(
	predicate.GenerationChangedPredicate{},
	predicate.AnnotationChangedPredicate{},
	predicate.Funcs{UpdateFunc: func(e event.UpdateEvent) bool {
		return !e.ObjectNew.GetDeletionTimestamp().Equal(e.ObjectOld.GetDeletionTimestamp())
	}},
)

// Setup registers the metrics and one controller per enabled resource with mgr.
func Setup(mgr ctrl.Manager, set *descriptor.Set, opts Options) error {
	if opts.Namespace == "" || opts.Workers < 1 || opts.Transport == nil || opts.CredentialsTTL <= 0 {
		return errors.New("controller options need a namespace, workers, a transport and a credentials TTL")
	}
	eng := engine.New(opts.Transport)
	drift := newDriftTracker()
	for _, c := range append(eng.Collectors(), drift.collectors()...) {
		if err := crmetrics.Registry.Register(c); err != nil {
			return fmt.Errorf("register metrics: %w", err)
		}
	}
	creds := newCredentialStore(mgr.GetAPIReader(), opts.Namespace, opts.CredentialsTTL)
	for _, res := range set.Resources {
		c := res.Spec.CRD
		r := &Reconciler{
			client: mgr.GetClient(), reader: mgr.GetAPIReader(), resource: res, engine: eng, creds: creds, drift: drift,
			gvk:    schema.GroupVersionKind{Group: c.Group, Version: c.Version, Kind: c.Kind},
			events: mgr.GetEventRecorder("kbridge"),
		}
		err := ctrl.NewControllerManagedBy(mgr).
			For(r.newObject(), builder.WithPredicates(relevantChange)).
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

// CheckCRDs verifies that the ProviderConfig CRD and the CRD of every enabled resource are
// installed and serve the expected version, so that an incomplete install fails at startup.
func CheckCRDs(ctx context.Context, reader client.Reader, set *descriptor.Set) error {
	want := map[string]string{api.ProviderConfigPlural + "." + api.Group: api.Version}
	for _, r := range set.Resources {
		c := r.Spec.CRD
		want[api.Plural(c.Kind)+"."+c.Group] = c.Version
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
