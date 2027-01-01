// Package httpapi is the HTTP layer every Switchyard service puts around its
// own routes: request IDs, the access log, tracing, metrics, panic recovery
// and errors in the service's own shape.
package httpapi

import (
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"slices"
	"time"
)

// Codes of the errors this package answers itself.
const (
	CodeInternal            = "internal_error"
	codeInvalidServiceToken = "invalid_service_token"
	CodeMethodNotAllowed    = "method_not_allowed"
	CodeNotFound            = "not_found"
	CodeTooManyAttempts     = "too_many_attempts"
	CodeUnauthorized        = "unauthorized"
)

// StatusClientClosed records a request the client abandoned (nginx's 499).
const StatusClientClosed = 499

// HeaderRequestID carries the request's ID, kept from the caller when sane.
const HeaderRequestID = "X-Request-ID"

// bearerPrefix starts an Authorization header that carries a token.
const bearerPrefix = "Bearer "

// ErrorWriter answers a request with an error, in the shape the service's API
// documents.
type ErrorWriter func(w http.ResponseWriter, status int, code, message string)

// HandlerOptions is what NewHandler wraps the routes in.
type HandlerOptions struct {
	Logger     *slog.Logger
	WriteError ErrorWriter
	// Requests is told about every request; nil observes nothing.
	Requests RequestObserver
	// Tracing traces every request; the zero value traces nothing.
	Tracing Tracing
}

// Route is one entry of a service's routing table.
type Route struct {
	Method  string
	Path    string
	Handler http.HandlerFunc
	// Quiet routes (probes, scrapes) stay out of the access log.
	Quiet bool
}

// NewHandler serves routes, giving every request an ID, a trace span, metrics
// and an access-log line.
func NewHandler(routes []Route, options HandlerOptions) http.Handler {
	mux := http.NewServeMux()
	var quiet []string
	for _, route := range routes {
		mux.HandleFunc(route.Method+" "+route.Path, route.Handler)
		if route.Quiet {
			quiet = append(quiet, route.Path)
		}
	}
	handler := withRecovery(options.Logger, options.WriteError, withUnroutedErrors(options.WriteError, mux))
	return observe(options.Requests, options.Tracing, withRequestID(withAccessLog(options.Logger, quiet, handler)))
}

// WriteJSON writes body as JSON with status. A 401 names the scheme the
// client must use, unless the caller already has.
func WriteJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if status == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n')) // the client may have gone; nothing else to do
}

// withRequestID keeps a sane X-Request-ID from the caller, or makes one,
// and echoes it on the response.
func withRequestID(next http.Handler) http.Handler {
	saneID := regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(HeaderRequestID)
		if !saneID.MatchString(id) {
			id = rand.Text()
			r.Header.Set(HeaderRequestID, id)
		}
		w.Header().Set(HeaderRequestID, id)
		next.ServeHTTP(w, r)
	})
}

// withAccessLog logs one line per request, except for the quiet paths.
func withAccessLog(logger *slog.Logger, quiet []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(quiet, r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(recorder, r)
		logger.LogAttrs(r.Context(), slog.LevelInfo, "request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", recorder.statusOrOK()),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("request_id", r.Header.Get(HeaderRequestID)),
		)
	})
}

// withRecovery logs a handler's panic and answers 500, so the request is still
// counted and traced. An answer already begun is cut off instead.
func withRecovery(logger *slog.Logger, writeError ErrorWriter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := &statusRecorder{ResponseWriter: w}
		defer func() {
			if cause := recover(); cause != nil {
				logPanic(logger, r, cause)
				if recorder.status != 0 {
					panic(http.ErrAbortHandler)
				}
				writeError(recorder, http.StatusInternalServerError, CodeInternal, "internal error")
			}
		}()
		next.ServeHTTP(recorder, r)
	})
}

func logPanic(logger *slog.Logger, r *http.Request, cause any) {
	logger.ErrorContext(r.Context(), "request handler panicked",
		slog.Any("error", cause), slog.String("stack", string(debug.Stack())))
}

// withUnroutedErrors answers what no route serves, 404 or 405, in the shape of every
// other error; the mux alone answers in plain text.
func withUnroutedErrors(writeError ErrorWriter, mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuser, pattern := mux.Handler(r)
		if pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		refusal := &bodyDiscarder{ResponseWriter: w}
		refuser.ServeHTTP(refusal, r) // sets Allow on a 405
		if refusal.status == http.StatusMethodNotAllowed {
			writeError(w, refusal.status, CodeMethodNotAllowed, "this path does not take "+r.Method)
			return
		}
		writeError(w, http.StatusNotFound, CodeNotFound, "no such path")
	})
}
