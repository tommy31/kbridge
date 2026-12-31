package loadtest

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// queueRegistry returns a registry that holds the workqueue metrics with the given values.
func queueRegistry(t *testing.T, depth float64, waits ...float64) *prometheus.Registry {
	t.Helper()
	reg := prometheus.NewRegistry()
	g := prometheus.NewGauge(prometheus.GaugeOpts{Name: queueDepthMetric, Help: "test"})
	h := prometheus.NewHistogram(prometheus.HistogramOpts{Name: queueLatencyMetric, Help: "test"})
	if err := reg.Register(g); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(h); err != nil {
		t.Fatal(err)
	}
	g.Set(depth)
	for _, w := range waits {
		h.Observe(w)
	}
	return reg
}

// TestCPUSecondsIsNonNegative reads the CPU time of the test process.
func TestCPUSecondsIsNonNegative(t *testing.T) {
	cpu, err := CPUSeconds()
	if err != nil {
		t.Fatal(err)
	}
	if cpu < 0 {
		t.Fatalf("cpu seconds %v", cpu)
	}
}

// TestWorkqueueSnapshotSumsDepthAndWaits reads the depth and the sum and count of the waits.
func TestWorkqueueSnapshotSumsDepthAndWaits(t *testing.T) {
	reg := queueRegistry(t, 7, 0.5, 1.5)
	got, err := WorkqueueSnapshot(reg)
	if err != nil {
		t.Fatal(err)
	}
	if got.Depth != 7 || got.WaitSum != 2 || got.WaitCount != 2 {
		t.Fatalf("snapshot %+v, want depth 7, wait sum 2 and count 2", got)
	}
}

// failingGatherer gathers two samples of the same series, which the registry refuses.
type failingGatherer struct{}

// Describe describes the duplicated metric.
func (failingGatherer) Describe(ch chan<- *prometheus.Desc) {
	ch <- prometheus.NewDesc("duplicated_total", "test", nil, nil)
}

// Collect emits the same sample twice.
func (failingGatherer) Collect(ch chan<- prometheus.Metric) {
	m := prometheus.MustNewConstMetric(prometheus.NewDesc("duplicated_total", "test", nil, nil), prometheus.CounterValue, 1)
	ch <- m
	ch <- m
}

// brokenRegistry returns a registry whose gather fails.
func brokenRegistry(t *testing.T) *prometheus.Registry {
	t.Helper()
	reg := prometheus.NewRegistry()
	if err := reg.Register(failingGatherer{}); err != nil {
		t.Fatal(err)
	}
	return reg
}

// TestWorkqueueSnapshotReportsGatherErrors returns the failure of a gather.
func TestWorkqueueSnapshotReportsGatherErrors(t *testing.T) {
	if _, err := WorkqueueSnapshot(brokenRegistry(t)); err == nil {
		t.Fatal("a failing gather was not reported")
	}
}

// TestSamplerKeepsPeaks records the largest heap, goroutine count and queue depth seen while it runs.
func TestSamplerKeepsPeaks(t *testing.T) {
	s := NewSampler(queueRegistry(t, 3))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := s.Run(ctx, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	p := s.Peaks()
	if p.QueueDepth != 3 || p.HeapInUse == 0 || p.Goroutines == 0 {
		t.Fatalf("peaks %+v, want queue depth 3 and a sampled heap and goroutines", p)
	}
}

// TestSamplerStopsOnGatherError ends the run with the error of the metrics.
func TestSamplerStopsOnGatherError(t *testing.T) {
	s := NewSampler(brokenRegistry(t))
	if err := s.Run(context.Background(), time.Millisecond); err == nil {
		t.Fatal("the run went on past a failed gather")
	}
}
