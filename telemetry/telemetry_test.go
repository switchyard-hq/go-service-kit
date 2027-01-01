package telemetry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/switchyard-hq/go-service-kit/config"
)

// otlpServer records the paths OTLP exporters post to.
type otlpServer struct {
	mu    sync.Mutex
	paths []string
}

func (s *otlpServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	s.mu.Lock()
	s.paths = append(s.paths, r.URL.Path)
	s.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (s *otlpServer) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

func TestSetup_NoopWithoutEndpoints(t *testing.T) {
	t.Parallel()
	telemetry, err := Setup(t.Context(), "switchyard", "dev", config.Telemetry{})
	require.NoError(t, err)
	_, span := telemetry.Tracer.Tracer("test").Start(t.Context(), "request")
	defer span.End()
	assert.False(t, span.IsRecording(), "spans cost nothing")
	assert.Empty(t, telemetry.LogHandlers)
}

func TestSetup_ExportsTracesAndLogs(t *testing.T) {
	t.Parallel()
	collector := &otlpServer{}
	server := httptest.NewServer(collector)
	t.Cleanup(server.Close)

	telemetry, err := Setup(t.Context(), "switchyard", "dev", config.Telemetry{
		TracesURL: server.URL + "/v1/traces", LogsURL: server.URL + "/otlp/v1/logs",
	})
	require.NoError(t, err)
	ctx, span := telemetry.Tracer.Tracer("test").Start(t.Context(), "request")
	slog.New(telemetry.LogHandlers[0]).InfoContext(ctx, "hello")
	span.End()
	ended, end := context.WithCancel(t.Context())
	end()
	var logs bytes.Buffer
	telemetry.Flush(ended, slog.New(slog.NewJSONHandler(&logs, nil)))

	assert.ElementsMatch(t, []string{"/v1/traces", "/otlp/v1/logs"}, collector.received(),
		"what is buffered is sent, even after the service was told to stop")
	assert.Empty(t, logs.String())
}

func TestSetup_PropagatesW3CTraceContext(t *testing.T) {
	t.Parallel()
	telemetry, err := Setup(t.Context(), "switchyard", "dev", config.Telemetry{})
	require.NoError(t, err)
	assert.Contains(t, telemetry.Propagator.Fields(), "traceparent")
}

func TestFlush_WarnsOfWhatWasNotSent(t *testing.T) {
	t.Parallel()
	telemetry := &Telemetry{shutdowns: []func(context.Context) error{
		func(context.Context) error { return errors.New("collector down") },
	}}
	var logs bytes.Buffer
	telemetry.Flush(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
	assert.Contains(t, logs.String(), "collector down")
}
