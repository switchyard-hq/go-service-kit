// Package httpserver runs a service's HTTP server: graceful shutdown, health
// probes, the client's address behind a proxy, and a private pprof port.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/switchyard-hq/go-service-kit/config"
)

// forceGrace is how long cancelled handlers get before connections close.
const forceGrace = 2 * time.Second

// Serve serves handler until ctx is done, then shuts down gracefully: health
// reports not ready for the shutdown delay, so load balancers send no more,
// and then requests in flight get the drain timeout. The two must fit in the
// platform's grace period (30s on Kubernetes by default).
func Serve(ctx context.Context, settings config.Server, handler http.Handler, health *Health) error {
	listener, err := listen(ctx, settings.Port)
	if err != nil {
		return err
	}
	return serveReady(ctx, settings, listener, handler, health)
}

// ServeDebug serves pprof on the debug port until ctx ends; the returned
// channel closes when it has stopped. With no debug port it is closed at
// once. Listening happens before it returns, so a port in use fails startup.
func ServeDebug(ctx context.Context, settings config.Server) (<-chan struct{}, error) {
	done := make(chan struct{})
	if settings.DebugPort == 0 {
		close(done)
		return done, nil
	}
	listener, err := listen(ctx, settings.DebugPort)
	if err != nil {
		return nil, fmt.Errorf("debug port: %w", err)
	}
	server := &http.Server{Handler: debugHandler(), ReadHeaderTimeout: settings.ReadHeaderTimeout}
	go func() {
		defer close(done)
		_ = serve(ctx, server, listener, settings.DrainTimeout)
	}()
	return done, nil
}

func listen(ctx context.Context, port int) (net.Listener, error) {
	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return nil, fmt.Errorf("listen: %w", err)
	}
	return listener, nil
}

// serveReady is Serve on a listener already open.
func serveReady(
	ctx context.Context, settings config.Server, listener net.Listener, handler http.Handler, health *Health,
) error {
	serving, stopServing := context.WithCancel(context.WithoutCancel(ctx))
	defer stopServing()
	go func() {
		select {
		case <-ctx.Done():
		case <-serving.Done():
			return // the server stopped by itself
		}
		health.setNotReady()
		delay := time.NewTimer(settings.ShutdownDelay)
		defer delay.Stop()
		<-delay.C
		stopServing()
	}()
	return serve(serving, &http.Server{
		Handler:           withClientAddress(settings.ProxyPrefixes(), handler),
		ReadHeaderTimeout: settings.ReadHeaderTimeout,
		IdleTimeout:       settings.IdleTimeout,
	}, listener, settings.DrainTimeout)
}

// serve serves server on listener until ctx is done, then stops accepting,
// gives in-flight requests drainTimeout, cancels the rest and closes. It owns
// server: it sets BaseContext and wraps Handler, which must be set.
func serve(ctx context.Context, server *http.Server, listener net.Listener, drainTimeout time.Duration) error {
	baseCtx, cancelBase := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelBase()
	server.BaseContext = func(net.Listener) context.Context { return baseCtx }

	var inflight sync.WaitGroup
	next := server.Handler
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inflight.Add(1)
		defer inflight.Done()
		next.ServeHTTP(w, r)
	})

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	return shutdown(ctx, server, cancelBase, &inflight, drainTimeout, serveErr)
}

// shutdown drains under an uncancelled copy of ctx bounded by drainTimeout.
func shutdown(
	ctx context.Context,
	server *http.Server,
	cancelBase context.CancelFunc,
	inflight *sync.WaitGroup,
	drainTimeout time.Duration,
	serveErr <-chan error,
) error {
	drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainTimeout)
	defer cancel()
	err := server.Shutdown(drainCtx)
	if errors.Is(err, context.DeadlineExceeded) {
		cancelBase()
		waitWithTimeout(inflight, forceGrace)
		err = server.Close()
	}
	if serr := <-serveErr; serr != nil && !errors.Is(serr, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", serr)
	}
	if err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}

// waitWithTimeout waits for wg, but no longer than timeout.
func waitWithTimeout(wg *sync.WaitGroup, timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}
