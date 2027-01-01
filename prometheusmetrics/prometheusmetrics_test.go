package prometheusmetrics

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestHandler_ExposesExemplars(t *testing.T) {
	t.Parallel()
	registry := NewRegistry()
	requests := prometheus.NewCounter(prometheus.CounterOpts{Name: "test_requests_total", Help: "Requests."})
	registry.MustRegister(requests)
	exemplars, ok := requests.(prometheus.ExemplarAdder)
	require.True(t, ok)
	exemplars.AddWithExemplar(1, prometheus.Labels{"trace_id": "4bf92f3577b34da6a3ce929d0e0e4736"})

	request := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	request.Header.Set("Accept", "application/openmetrics-text; version=1.0.0")
	recorder := httptest.NewRecorder()
	Handler(registry).ServeHTTP(recorder, request)

	body, err := io.ReadAll(recorder.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), `test_requests_total 1.0 # {trace_id="4bf92f3577b34da6a3ce929d0e0e4736"} 1.0`)
	assert.Contains(t, string(body), "go_goroutines", "runtime metrics")
}

func TestObserveDuration_KeepsTheTraceAsExemplar(t *testing.T) {
	t.Parallel()
	registry := prometheus.NewRegistry()
	durations := NewFactory(registry).Histogram("call_seconds", "Calls.", []float64{1}, "peer")
	ctx, span := sdktrace.NewTracerProvider().Tracer("test").Start(t.Context(), "call")
	defer span.End()
	ObserveDuration(t.Context(), durations.WithLabelValues("untraced"), time.Millisecond)
	ObserveDuration(ctx, durations.WithLabelValues("traced"), time.Millisecond)

	families, err := registry.Gather()
	require.NoError(t, err)
	require.Len(t, families, 1)
	assert.Equal(t, "switchyard_call_seconds", families[0].GetName())
	traced, untraced := families[0].GetMetric()[0], families[0].GetMetric()[1] // sorted by label
	assert.Equal(t, span.SpanContext().TraceID().String(),
		traced.GetHistogram().GetBucket()[0].GetExemplar().GetLabel()[0].GetValue())
	assert.Nil(t, untraced.GetHistogram().GetBucket()[0].GetExemplar())
}
