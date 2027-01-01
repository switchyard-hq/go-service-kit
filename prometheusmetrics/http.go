package prometheusmetrics

import (
	"context"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// HTTP holds the metrics of the requests a service serves, under the same
// names in every service. It is an httpapi.RequestObserver.
type HTTP struct {
	requests *prometheus.CounterVec   // route, method, status
	duration *prometheus.HistogramVec // route, method
	inflight prometheus.Gauge
}

// NewHTTP registers the HTTP request metrics on registry, with durations
// counted in buckets (seconds).
func NewHTTP(registry prometheus.Registerer, buckets []float64) *HTTP {
	factory := NewFactory(registry)
	return &HTTP{
		requests: factory.Counter("http_requests_total", "HTTP requests, by route pattern, method and status.",
			"route", "method", "status"),
		duration: factory.Histogram("http_request_duration_seconds",
			"HTTP request duration, by route pattern and method.", buckets, "route", "method"),
		inflight: factory.Gauge("inflight_requests", "HTTP requests being served."),
	}
}

// AdminRequestBuckets span a probe (a millisecond) to a large report (seconds).
func AdminRequestBuckets() []float64 {
	return []float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}
}

// RequestStarted counts a request in flight.
func (h *HTTP) RequestStarted(context.Context) { h.inflight.Inc() }

// RequestFinished counts a request and its duration, with the trace ID as
// an exemplar.
func (h *HTTP) RequestFinished(ctx context.Context, route, method string, status int, elapsed time.Duration) {
	h.inflight.Dec()
	h.requests.WithLabelValues(route, method, strconv.Itoa(status)).Inc()
	ObserveDuration(ctx, h.duration.WithLabelValues(route, method), elapsed)
}
