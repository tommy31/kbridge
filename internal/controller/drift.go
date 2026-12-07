package controller

import (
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
