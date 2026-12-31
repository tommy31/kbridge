package outbound

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// metrics counts and times provider API calls. Labels stay bounded: no object name.
type metrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// newMetrics builds the collectors of the outbound requests.
func newMetrics() *metrics {
	return &metrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "kbridge_api_requests_total",
			Help: "HTTP requests sent to provider APIs, by provider, method and status code.",
		}, []string{"provider", "method", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "kbridge_api_request_duration_seconds",
			Help:    "Latency of provider API requests.",
			Buckets: prometheus.DefBuckets,
		}, []string{"provider"}),
	}
}

// observe records one request outcome.
func (m *metrics) observe(provider, method, code string, d time.Duration) {
	m.requests.WithLabelValues(provider, method, code).Inc()
	m.duration.WithLabelValues(provider).Observe(d.Seconds())
}

// collectors lists the collectors to register.
func (m *metrics) collectors() []prometheus.Collector {
	return []prometheus.Collector{m.requests, m.duration}
}
