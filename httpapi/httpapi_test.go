package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// observed records what the handler tells its observer.
type observed struct {
	started  int
	finished []string // "METHOD route status"
}

func (o *observed) RequestStarted(context.Context) { o.started++ }

func (o *observed) RequestFinished(_ context.Context, route, method string, status int, _ time.Duration) {
	o.finished = append(o.finished, method+" "+route+" "+http.StatusText(status))
}

// writeTestError is a service's error shape.
func writeTestError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, map[string]string{"code": code, "message": message})
}

// newTestHandler serves a route for each outcome a request can have.
func newTestHandler(logs *bytes.Buffer, options HandlerOptions) http.Handler {
	options.Logger = slog.New(slog.NewJSONHandler(logs, nil))
	options.WriteError = writeTestError
	answer := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	return NewHandler([]Route{
		{Method: http.MethodGet, Path: "/health", Handler: answer(http.StatusOK), Quiet: true},
		{Method: http.MethodGet, Path: "/teams/{id}", Handler: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("team"))
		}},
		{Method: http.MethodGet, Path: "/down", Handler: answer(http.StatusBadGateway)},
		{Method: http.MethodGet, Path: "/bug", Handler: func(http.ResponseWriter, *http.Request) { panic("a bug") }},
		{Method: http.MethodGet, Path: "/late-bug", Handler: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			panic("a bug")
		}},
	}, options)
}

func call(t *testing.T, handler http.Handler, method, path string, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestNewHandler_LogsEveryRequestButQuietOnes(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	handler := newTestHandler(&logs, HandlerOptions{})
	call(t, handler, http.MethodGet, "/health")
	assert.Empty(t, logs.String(), "probes are not logged")

	call(t, handler, http.MethodGet, "/teams/7", "X-Request-ID", "req-1")
	var line map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &line))
	assert.Contains(t, line, "duration_ms")
	for key, want := range map[string]any{
		"msg": "request", "method": "GET", "path": "/teams/7", "status": float64(http.StatusOK), "request_id": "req-1",
	} {
		assert.Equal(t, want, line[key], key)
	}
}

func TestNewHandler_RequestID(t *testing.T) {
	t.Parallel()
	handler := newTestHandler(&bytes.Buffer{}, HandlerOptions{})
	tests := map[string]struct {
		sent     string
		keepSent bool
	}{
		"kept when sane":     {sent: "abc-123_x.y", keepSent: true},
		"made when missing":  {sent: ""},
		"made when insane":   {sent: "bad id\twith spaces"},
		"made when too long": {sent: strings.Repeat("a", 129)},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := call(t, handler, http.MethodGet, "/health", "X-Request-ID", test.sent).Header().Get("X-Request-ID")
			assert.NotEmpty(t, got)
			assert.Equal(t, test.keepSent, got == test.sent)
		})
	}
}

func TestNewHandler_RefusesInTheServicesErrorShape(t *testing.T) {
	t.Parallel()
	handler := newTestHandler(&bytes.Buffer{}, HandlerOptions{})
	unknown := call(t, handler, http.MethodGet, "/nope")
	assert.Equal(t, http.StatusNotFound, unknown.Code)
	assert.JSONEq(t, `{"code":"not_found","message":"no such path"}`, unknown.Body.String())

	wrongMethod := call(t, handler, http.MethodDelete, "/health")
	assert.Equal(t, http.StatusMethodNotAllowed, wrongMethod.Code)
	assert.JSONEq(t, `{"code":"method_not_allowed","message":"this path does not take DELETE"}`, wrongMethod.Body.String())
	assert.Equal(t, "GET, HEAD", wrongMethod.Header().Get("Allow"))
}

func TestNewHandler_RecoversFromPanics(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	observer := &observed{}
	handler := newTestHandler(&logs, HandlerOptions{Requests: observer})
	answer := call(t, handler, http.MethodGet, "/bug")
	assert.JSONEq(t, `{"code":"internal_error","message":"internal error"}`, answer.Body.String())
	assert.Contains(t, logs.String(), `"msg":"request handler panicked","error":"a bug"`)
	assert.Equal(t, []string{"GET /bug Internal Server Error"}, observer.finished)

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() { call(t, handler, http.MethodGet, "/late-bug") },
		"an answer already begun is cut off")
}

func TestNewHandler_ReportsEachRequestByRoutePattern(t *testing.T) {
	t.Parallel()
	observer := &observed{}
	handler := newTestHandler(&bytes.Buffer{}, HandlerOptions{Requests: observer})
	call(t, handler, http.MethodGet, "/teams/7")
	call(t, handler, http.MethodGet, "/nope/7")
	assert.Equal(t, 2, observer.started)
	assert.Equal(t, []string{"GET /teams/{id} OK", "GET unmatched Not Found"}, observer.finished,
		"labelled by pattern, never by raw path, so IDs cannot explode the series")
}

func TestNewHandler_TracesEachRequest(t *testing.T) {
	t.Parallel()
	recorder := tracetest.NewSpanRecorder()
	handler := newTestHandler(&bytes.Buffer{}, HandlerOptions{Tracing: Tracing{
		Tracer:     sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("test"),
		Propagator: propagation.TraceContext{},
	}})
	const callerTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	call(t, handler, http.MethodGet, "/teams/7", "Traceparent", "00-"+callerTrace+"-00f067aa0ba902b7-01")
	call(t, handler, http.MethodGet, "/nope")
	call(t, handler, http.MethodGet, "/down")

	spans := recorder.Ended()
	require.Len(t, spans, 3)
	served, unknown, failed := spans[0], spans[1], spans[2]
	assert.Equal(t, "GET /teams/{id}", served.Name())
	assert.Equal(t, trace.SpanKindServer, served.SpanKind())
	assert.Equal(t, callerTrace, served.SpanContext().TraceID().String(), "joins the caller's trace")
	assert.Contains(t, served.Attributes(), attribute.String("http.route", "/teams/{id}"))
	assert.Contains(t, served.Attributes(), attribute.Int("http.response.status_code", http.StatusOK))
	assert.Equal(t, "GET", unknown.Name(), "no route, so no path in the name")
	assert.Equal(t, codes.Unset, unknown.Status().Code, "a 404 is the caller's mistake")
	assert.Equal(t, codes.Error, failed.Status().Code, "a 5xx is the service's")
}

func TestArrivedAt(t *testing.T) {
	t.Parallel()
	before := time.Now()
	var arrived, handled time.Time
	recordArrival := func(_ http.ResponseWriter, r *http.Request) {
		handled = time.Now()
		arrived = ArrivedAt(r.Context())
	}
	routes := []Route{{Method: http.MethodGet, Path: "/", Handler: recordArrival}}
	handler := NewHandler(routes, HandlerOptions{Logger: slog.New(slog.DiscardHandler), WriteError: writeTestError})
	call(t, handler, http.MethodGet, "/")
	assert.WithinRange(t, arrived, before, handled)
	assert.WithinRange(t, ArrivedAt(t.Context()), handled, time.Now(), "now, outside a request")
}

func TestStatusRecorder_KeepsStreamingWorking(t *testing.T) {
	t.Parallel()
	answer := httptest.NewRecorder()
	recorder := &statusRecorder{ResponseWriter: answer}
	recorder.Flush()
	assert.True(t, answer.Flushed)
	assert.Same(t, answer, recorder.Unwrap())
}

func TestWriteJSON(t *testing.T) {
	t.Parallel()
	refused := httptest.NewRecorder()
	WriteJSON(refused, http.StatusUnauthorized, struct{}{})
	assert.Equal(t, "Bearer", refused.Header().Get("WWW-Authenticate"))
	assert.Equal(t, "application/json", refused.Header().Get("Content-Type"))

	own := httptest.NewRecorder()
	own.Header().Set("WWW-Authenticate", "Basic")
	WriteJSON(own, http.StatusUnauthorized, struct{}{})
	assert.Equal(t, "Basic", own.Header().Get("WWW-Authenticate"), "the caller's own stays")

	broken := httptest.NewRecorder()
	WriteJSON(broken, http.StatusOK, make(chan int))
	assert.Equal(t, http.StatusInternalServerError, broken.Code)
}

func TestServiceAuth_Guard(t *testing.T) {
	t.Parallel()
	const token = "a-service-token-of-32-characters!"
	_, err := NewServiceAuth("short")
	require.ErrorIs(t, err, errWeakServiceToken)
	auth, err := NewServiceAuth(token)
	require.NoError(t, err)
	guarded := auth.Guard(writeTestError, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	tests := map[string]struct {
		authorization string
		status        int
	}{
		"the token":      {"Bearer " + token, http.StatusNoContent},
		"another token":  {"Bearer " + strings.ToUpper(token), http.StatusUnauthorized},
		"another scheme": {"Basic " + token, http.StatusUnauthorized},
		"nothing":        {"", http.StatusUnauthorized},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			answer := call(t, guarded, http.MethodGet, "/internal", "Authorization", test.authorization)
			assert.Equal(t, test.status, answer.Code)
			refused := test.status == http.StatusUnauthorized
			assert.Equal(t, refused, strings.Contains(answer.Body.String(), codeInvalidServiceToken))
		})
	}
}

func TestWriteSwaggerUI(t *testing.T) {
	t.Parallel()
	recorder := httptest.NewRecorder()
	WriteSwaggerUI(recorder, "Ledger API")
	assert.Contains(t, recorder.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, recorder.Body.String(), "<title>Ledger API</title>")
	assert.Contains(t, recorder.Body.String(), `url: "/openapi.yaml"`)
}
