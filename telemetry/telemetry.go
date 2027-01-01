// Package telemetry exports a service's traces and logs over OTLP/HTTP.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/switchyard-hq/go-service-kit/config"
)

// flushTimeout bounds how long shutdown waits for buffered traces and logs.
const flushTimeout = 5 * time.Second

// Telemetry is the service's tracer provider and, when logs are exported,
// the log handler that sends them. Nothing here is global: the tracer
// provider is passed to what traces.
type Telemetry struct {
	// Tracer creates spans; a no-op provider when traces are off.
	Tracer trace.TracerProvider
	// Propagator carries trace context across HTTP and Kafka (W3C).
	Propagator propagation.TextMapPropagator
	// LogHandlers export log records; empty when logs are off.
	LogHandlers []slog.Handler

	shutdowns []func(context.Context) error
}

// Setup builds the exporters for the URLs in settings; with none,
// tracing is a no-op and nothing exports logs. Flush it when done.
func Setup(ctx context.Context, service, version string, settings config.Telemetry) (*Telemetry, error) {
	telemetry := &Telemetry{
		Tracer:     noop.NewTracerProvider(),
		Propagator: propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}),
	}
	if settings.TracesURL == "" && settings.LogsURL == "" {
		return telemetry, nil
	}
	serviceResource := resource.NewWithAttributes(semconv.SchemaURL,
		semconv.ServiceName(service), semconv.ServiceVersion(version))
	if settings.TracesURL != "" {
		exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(settings.TracesURL))
		if err != nil {
			return nil, fmt.Errorf("trace exporter: %w", err)
		}
		provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(serviceResource))
		telemetry.Tracer = provider
		telemetry.shutdowns = append(telemetry.shutdowns, provider.Shutdown)
	}
	if settings.LogsURL != "" {
		exporter, err := otlploghttp.New(ctx, otlploghttp.WithEndpointURL(settings.LogsURL))
		if err != nil {
			return nil, errors.Join(fmt.Errorf("log exporter: %w", err), telemetry.shutdown(ctx))
		}
		provider := sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewBatchProcessor(exporter)),
			sdklog.WithResource(serviceResource))
		telemetry.LogHandlers = []slog.Handler{otelslog.NewHandler(service, otelslog.WithLoggerProvider(provider))}
		telemetry.shutdowns = append(telemetry.shutdowns, provider.Shutdown)
	}
	return telemetry, nil
}

// Flush sends the traces and logs still buffered and stops the exporters,
// within flushTimeout, even after ctx has ended.
func (t *Telemetry) Flush(ctx context.Context, logger *slog.Logger) {
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
	defer cancel()
	if err := t.shutdown(flushCtx); err != nil {
		logger.Warn("telemetry not all sent before shutdown", slog.Any("error", err))
	}
}

func (t *Telemetry) shutdown(ctx context.Context) error {
	var errs []error
	for _, shutdown := range t.shutdowns {
		if err := shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
