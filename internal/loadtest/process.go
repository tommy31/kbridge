package loadtest

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Names of the controller-runtime workqueue metrics, which the controller registers in the default registry.
const (
	queueDepthMetric   = "workqueue_depth"
	queueLatencyMetric = "workqueue_queue_duration_seconds"
)

// CPUSeconds returns the user and system CPU time that this process has used so far.
func CPUSeconds() (float64, error) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0, fmt.Errorf("getrusage: %w", err)
	}
	return timevalSeconds(ru.Utime) + timevalSeconds(ru.Stime), nil
}

// timevalSeconds converts a time value to seconds.
func timevalSeconds(tv syscall.Timeval) float64 {
	return float64(tv.Sec) + float64(tv.Usec)/1e6
}

// QueueSnapshot holds the workqueue totals: the depth of all queues now, and the sum and count of the queue waits.
type QueueSnapshot struct {
	Depth     float64
	WaitSum   float64
	WaitCount uint64
}

// WorkqueueSnapshot reads the workqueue metrics that g holds. The waits are cumulative since the process started.
func WorkqueueSnapshot(g prometheus.Gatherer) (QueueSnapshot, error) {
	families, err := g.Gather()
	if err != nil {
		return QueueSnapshot{}, fmt.Errorf("gather workqueue metrics: %w", err)
	}
	var s QueueSnapshot
	for _, mf := range families {
		switch mf.GetName() {
		case queueDepthMetric:
			for _, m := range mf.GetMetric() {
				s.Depth += m.GetGauge().GetValue()
			}
		case queueLatencyMetric:
			for _, m := range mf.GetMetric() {
				s.WaitSum += m.GetHistogram().GetSampleSum()
				s.WaitCount += m.GetHistogram().GetSampleCount()
			}
		}
	}
	return s, nil
}

// Peaks are the largest values that a Sampler has seen.
type Peaks struct {
	HeapInUse  uint64
	Goroutines int
	QueueDepth float64
}

// Sampler polls the heap, the goroutines and the workqueue depth of the process while a scenario runs.
type Sampler struct {
	workqueues prometheus.Gatherer
	mu         sync.Mutex
	peaks      Peaks
}

// NewSampler returns a sampler that reads the workqueue metrics from workqueues.
func NewSampler(workqueues prometheus.Gatherer) *Sampler {
	return &Sampler{workqueues: workqueues}
}

// Run samples every interval until ctx is done, and returns the error of a failed read of the metrics.
func (s *Sampler) Run(ctx context.Context, every time.Duration) error {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if err := s.sample(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// sample reads the current values and keeps the peaks.
func (s *Sampler) sample() error {
	q, err := WorkqueueSnapshot(s.workqueues)
	if err != nil {
		return err
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peaks.HeapInUse = max(s.peaks.HeapInUse, ms.HeapInuse)
	s.peaks.Goroutines = max(s.peaks.Goroutines, runtime.NumGoroutine())
	s.peaks.QueueDepth = max(s.peaks.QueueDepth, q.Depth)
	return nil
}

// Peaks returns the largest values seen so far.
func (s *Sampler) Peaks() Peaks {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peaks
}
