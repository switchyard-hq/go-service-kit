package httpserver

import (
	"context"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/switchyard-hq/go-service-kit/config"
)

const (
	waitFor = 2 * time.Second
	tick    = 10 * time.Millisecond
)

type testServer struct {
	url    string
	cancel context.CancelFunc
	done   chan error
}

func startTestServer(t *testing.T, handler http.Handler, drainTimeout time.Duration) *testServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	server := &testServer{url: "http://" + listener.Addr().String(), cancel: cancel, done: make(chan error, 1)}
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: time.Second}
	go func() { server.done <- serve(ctx, httpServer, listener, drainTimeout) }()
	t.Cleanup(cancel)
	return server
}

func (server *testServer) requireStopped(t *testing.T) {
	t.Helper()
	select {
	case err := <-server.done:
		require.NoError(t, err)
	case <-time.After(waitFor):
		require.Fail(t, "serve did not return")
	}
}

// get reports whether a GET to url got any response.
func get(client *http.Client, url string) bool {
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

func TestServe_DrainsInFlightBeforeExit(t *testing.T) {
	t.Parallel()
	started, release := make(chan struct{}), make(chan struct{})
	server := startTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "done")
	}), waitFor)
	body := make(chan string, 1)
	go func() {
		resp, err := http.Get(server.url)
		if err != nil {
			body <- err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(resp.Body)
		body <- string(data)
	}()
	<-started
	server.cancel()
	assert.Never(t, func() bool { return len(server.done) > 0 }, 100*time.Millisecond, tick,
		"serve returned before the in-flight request finished")
	close(release)
	assert.Equal(t, "done", <-body)
	server.requireStopped(t)
}

func TestServe_CancelsLongHandlersAfterDrain(t *testing.T) {
	t.Parallel()
	started, cancelled := make(chan struct{}), make(chan struct{})
	server := startTestServer(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(cancelled)
	}), 100*time.Millisecond)
	go get(http.DefaultClient, server.url)
	<-started
	server.cancel()
	assert.Eventually(t, func() bool {
		select {
		case <-cancelled:
			return true
		default:
			return false
		}
	}, waitFor, tick, "handler context was not cancelled after the drain timeout")
	server.requireStopped(t)
}

func TestServe_ErrorsOnClosedListener(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	_ = listener.Close()
	server := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Second}
	assert.Error(t, serve(context.Background(), server, listener, time.Second))
}

func TestServe_TurnsNotReadyBeforeItStops(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	health := NewHealth(nil)
	settings := config.Server{ReadHeaderTimeout: time.Second, ShutdownDelay: 300 * time.Millisecond, DrainTimeout: waitFor}
	ctx, shutDown := context.WithCancel(t.Context())
	defer shutDown()
	done := make(chan error, 1)
	go func() { done <- serveReady(ctx, settings, listener, health, health) }()
	ready := func() int {
		response, err := http.Get("http://" + listener.Addr().String() + "/ready")
		if err != nil {
			return 0
		}
		defer func() { _ = response.Body.Close() }()
		return response.StatusCode
	}
	assert.Equal(t, http.StatusOK, ready())
	shutDown()
	assert.Eventually(t, func() bool { return ready() == http.StatusServiceUnavailable }, waitFor, tick,
		"still serving, but not ready")
	require.NoError(t, <-done)
}

func TestServe_ErrorsOnAPortInUse(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", ":0") //nolint:gosec // as the server binds
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	taken := listener.Addr().(*net.TCPAddr).Port
	require.Error(t, Serve(t.Context(), config.Server{Port: taken}, http.NotFoundHandler(), NewHealth(nil)))
	_, err = ServeDebug(t.Context(), config.Server{DebugPort: taken})
	require.ErrorContains(t, err, "debug port")
}

func TestServeDebug(t *testing.T) {
	t.Parallel()
	off, err := ServeDebug(t.Context(), config.Server{})
	require.NoError(t, err)
	<-off // no debug port: stopped already

	listener, err := net.Listen("tcp", ":0") //nolint:gosec // as the server binds
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	ctx, stop := context.WithCancel(t.Context())
	done, err := ServeDebug(ctx, config.Server{DebugPort: port, ReadHeaderTimeout: time.Second, DrainTimeout: time.Second})
	require.NoError(t, err)
	assert.True(t, get(http.DefaultClient, "http://127.0.0.1:"+strconv.Itoa(port)+"/debug/pprof/cmdline"))
	stop()
	<-done
}
