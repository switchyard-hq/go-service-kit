package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

// unmatched labels requests no route served.
const unmatched = "unmatched"

// RequestObserver is told about every request, for metrics.
type RequestObserver interface {
	RequestStarted(ctx context.Context)
	// RequestFinished reports the route pattern that served the request
	// ("unmatched" when none did), its method, status and duration.
	RequestFinished(ctx context.Context, route, method string, status int, elapsed time.Duration)
}

// Tracing starts a server span for every request, joining the caller's
// trace when the request carries one (W3C traceparent). Zero values trace
// nothing.
type Tracing struct {
	Tracer     trace.Tracer
	Propagator propagation.TextMapPropagator
}

// arrivalKey is the context key of the time a request arrived.
type arrivalKey struct{}

// ArrivedAt is when ctx's request arrived; now, outside NewHandler's handler.
func ArrivedAt(ctx context.Context) time.Time {
	if arrival, ok := ctx.Value(arrivalKey{}).(time.Time); ok {
		return arrival
	}
	return time.Now()
}

// observe traces every request and tells observer about it.
func observe(observer RequestObserver, tracing Tracing, next http.Handler) http.Handler {
	if tracing.Tracer == nil {
		tracing.Tracer = noop.NewTracerProvider().Tracer("")
	}
	if tracing.Propagator == nil {
		tracing.Propagator = propagation.NewCompositeTextMapPropagator()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx := tracing.Propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := tracing.Tracer.Start(ctx, r.Method, trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(semconv.HTTPRequestMethodKey.String(r.Method)))
		defer span.End()
		ctx = context.WithValue(ctx, arrivalKey{}, start)
		r = r.WithContext(ctx)
		if observer != nil {
			observer.RequestStarted(ctx)
		}
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		route, status := unmatched, recorder.statusOrOK()
		if _, path, ok := strings.Cut(r.Pattern, " "); ok { // the mux set "METHOD /path"
			route = path
			span.SetName(r.Method + " " + route)
			span.SetAttributes(semconv.HTTPRoute(route))
		}
		span.SetAttributes(semconv.HTTPResponseStatusCode(status))
		if status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, http.StatusText(status))
		}
		if observer != nil {
			observer.RequestFinished(ctx, route, r.Method, status, time.Since(start))
		}
	})
}
