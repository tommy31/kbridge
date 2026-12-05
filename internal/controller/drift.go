package controller

import (
	"maps"
	"reflect"
	"slices"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

// driftTracker counts drift detections and the resources currently drifted. Labels stay
// bounded at scale: group and kind only, object names go to events and logs.
type driftTracker struct {
	detected *prometheus.CounterVec
	drifted  *prometheus.GaugeVec
	mu       sync.Mutex
	current  map[schema.GroupKind]map[types.NamespacedName]struct{}
}

// newDriftTracker builds the drift collectors.
func newDriftTracker() *driftTracker {
	return &driftTracker{
		detected: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "kbridge_drift_detected_total",
			Help: "Drift detections between managed resources and their external objects.",
		}, []string{"group", "kind", "policy"}),
		drifted: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "kbridge_resources_drifted",
			Help: "Managed resources whose external object currently differs from the spec.",
		}, []string{"group", "kind"}),
		current: map[schema.GroupKind]map[types.NamespacedName]struct{}{},
	}
}

// collectors lists the collectors to register.
func (d *driftTracker) collectors() []prometheus.Collector {
	return []prometheus.Collector{d.detected, d.drifted}
}

// mark records whether an object is currently drifted and refreshes the gauge of its kind.
func (d *driftTracker) mark(gk schema.GroupKind, key types.NamespacedName, drifted bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	set := d.current[gk]
	if set == nil {
		set = map[types.NamespacedName]struct{}{}
		d.current[gk] = set
	}
	if drifted {
		set[key] = struct{}{}
	} else {
		delete(set, key)
	}
	d.drifted.WithLabelValues(gk.Group, gk.Kind).Set(float64(len(set)))
}

// changedFields returns the top-level keys present in both desired and observed whose values
// differ. A field the spec leaves unset is not managed; a field observe omits is not comparable.
func changedFields(desired, observed map[string]any) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(desired)) {
		if o, ok := observed[k]; ok && !equal(desired[k], o) {
			out = append(out, k)
		}
	}
	return out
}

// equal compares JSON values, treating integers and floats of the same value as equal.
func equal(a, b any) bool {
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, x := range av {
			if y, ok := bv[k]; !ok || !equal(x, y) {
				return false
			}
		}
		return true
	case []any:
		bv, ok := b.([]any)
		return ok && len(av) == len(bv) && !slices.ContainsFunc(indexes(av), func(i int) bool { return !equal(av[i], bv[i]) })
	}
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	return reflect.DeepEqual(a, b)
}

// indexes returns the indexes of a list.
func indexes(l []any) []int {
	out := make([]int, len(l))
	for i := range l {
		out[i] = i
	}
	return out
}

// number converts JSON numeric values to float64.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}
