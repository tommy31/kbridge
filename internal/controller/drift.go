package controller

import (
	"context"
	"log/slog"
	"strings"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	"kbridge/internal/descriptor"
)

// driftTracker counts drift by group and kind only: object names would make the metric labels unbounded.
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

// driftReport describes one drift to report. An external deletion has no fields.
type driftReport struct {
	policy descriptor.DriftPolicy
	reason string
	fields []string
}

// changedOutside words the message so that it reads the same for one field or several.
func changedOutside(fields []string) string {
	return "changed outside kbridge: " + strings.Join(fields, ", ")
}

// note returns the event message of the drift: what happened, then the policy applied.
func (d driftReport) note() string {
	what := changedOutside(d.fields)
	if d.reason == "ExternallyDeleted" {
		what = "deleted outside kbridge"
	}
	return what + "; drift policy " + string(d.policy)
}

// reportDrift names fields, never their values, which may be sensitive; the Ignore policy reports nothing.
func (r *Reconciler) reportDrift(ctx context.Context, m managed, d driftReport) {
	if d.policy == descriptor.DriftIgnore {
		return
	}
	gk := r.gvk.GroupKind()
	r.drift.detected.WithLabelValues(gk.Group, gk.Kind, string(d.policy)).Inc()
	r.warningEvent(m.obj, d.reason, "DetectDrift", d.note())
	slog.WarnContext(ctx, "drift detected", "group", gk.Group, "kind", gk.Kind, "namespace", m.obj.GetNamespace(),
		"name", m.obj.GetName(), "reason", d.reason, "fields", d.fields, "policy", string(d.policy))
}
