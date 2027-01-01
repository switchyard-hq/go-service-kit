// Package prometheusmetrics is the Prometheus side every Switchyard service shares:
// its registry, the /metrics handler, the metrics of the HTTP requests it
// serves, and a factory for its own metrics.
package prometheusmetrics

import (
	"context"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel/trace"
)

// Namespace prefixes every metric name. It is the system's name, not the
// service's, so dashboards and alerts read the same names from every service.
const Namespace = "switchyard"

// Factory builds metrics in the namespace and registers them.
type Factory struct {
	registry prometheus.Registerer
}

// NewRegistry returns a registry with the Go runtime and process
// collectors. Each service instance has its own, so tests never share one.
func NewRegistry() *prometheus.Registry {
	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return registry
}

// Handler serves registry for Prometheus. It answers in OpenMetrics when the
// scraper asks for it, the only format that carries exemplars (the trace ID
// of a sample).
func Handler(registry *prometheus.Registry) http.Handler {
	return promhttp.HandlerFor(registry, promhttp.HandlerOpts{EnableOpenMetrics: true, Registry: registry})
}

// NewFactory returns a factory that registers on registry.
func NewFactory(registry prometheus.Registerer) Factory {
	return Factory{registry: registry}
}

// ObserveDuration records elapsed in seconds, with the trace ID of ctx's span
// as the exemplar when there is one.
func ObserveDuration(ctx context.Context, observer prometheus.Observer, elapsed time.Duration) {
	span := trace.SpanContextFromContext(ctx)
	if exemplars, ok := observer.(prometheus.ExemplarObserver); ok && span.IsValid() {
		exemplars.ObserveWithExemplar(elapsed.Seconds(), prometheus.Labels{"trace_id": span.TraceID().String()})
		return
	}
	observer.Observe(elapsed.Seconds())
}

// Counter registers a counter with labels.
func (f Factory) Counter(name, help string, labels ...string) *prometheus.CounterVec {
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: Namespace, Name: name, Help: help}, labels)
	f.registry.MustRegister(counter)
	return counter
}

// Gauge registers a gauge.
func (f Factory) Gauge(name, help string) prometheus.Gauge {
	gauge := prometheus.NewGauge(prometheus.GaugeOpts{Namespace: Namespace, Name: name, Help: help})
	f.registry.MustRegister(gauge)
	return gauge
}

// Histogram registers a histogram with labels.
func (f Factory) Histogram(name, help string, buckets []float64, labels ...string) *prometheus.HistogramVec {
	histogram := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: Namespace, Name: name, Help: help, Buckets: buckets,
	}, labels)
	f.registry.MustRegister(histogram)
	return histogram
}
