package outbound

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// rateLimitWaitBuckets cover waits from one millisecond to about two minutes, the range of a token wait under load.
var rateLimitWaitBuckets = prometheus.ExponentialBuckets(0.001, 2, 18)

// metrics counts and times provider API calls. Labels stay bounded: no object name.
type metrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	waits    *prometheus.HistogramVec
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
		waits: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "kbridge_api_rate_limit_wait_seconds",
			Help:    "Time a provider API request waited for its rate limit token, including waits that ended by cancellation.",
			Buckets: rateLimitWaitBuckets,
		}, []string{"provider"}),
	}
}

// observe records one request outcome.
func (m *metrics) observe(provider, method, code string, d time.Duration) {
	m.requests.WithLabelValues(provider, method, code).Inc()
	m.duration.WithLabelValues(provider).Observe(d.Seconds())
}

// observeWait records how long a request waited for its rate limit token.
func (m *metrics) observeWait(provider string, d time.Duration) {
	m.waits.WithLabelValues(provider).Observe(d.Seconds())
}

// collectors lists the collectors to register.
func (m *metrics) collectors() []prometheus.Collector {
	return []prometheus.Collector{m.requests, m.duration, m.waits}
}
