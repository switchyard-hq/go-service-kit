package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/switchyard-hq/go-service-kit/secret"
)

const (
	// minAdminTokenLength keeps the admin token unguessable.
	minAdminTokenLength = 32
	// defaultMaxAuthFailures is how many bad tokens a client IP may send per
	// authFailureWindow, unless the service sets a limit.
	defaultMaxAuthFailures = 5
	authFailureWindow      = time.Minute
	// pruneFailuresOver is the number of tracked IPs above which expired
	// windows are dropped, so the map cannot grow without bound.
	pruneFailuresOver = 1024
)

// errWeakAdminToken means the configured admin token is too short.
var errWeakAdminToken = errors.New("admin token must be at least 32 characters")

// AuthFailureAuditor records failed admin logins.
type AuthFailureAuditor interface {
	RecordAuthFailure(ctx context.Context, clientIP string, at time.Time) error
}

// AdminTokenAuth checks the admin token scripts send. Every wrong one is
// audited, and a client IP that fails too often in a minute is answered 429
// until the minute ends, so the token cannot be guessed.
type AdminTokenAuth struct {
	token        []byte
	maxFailures  int
	auditor      AuthFailureAuditor
	now          func() time.Time
	logger       *slog.Logger
	mu           sync.Mutex
	failuresByIP map[string]failureWindow
}

// failureWindow counts one IP's bad tokens since the window started.
type failureWindow struct {
	count int
	since time.Time
}

// NewAdminTokenAuth checks the token is strong enough and returns the guard.
// maxFailures is the bad tokens an IP may send per minute; zero means 5.
func NewAdminTokenAuth(
	token secret.Value, maxFailures int, auditor AuthFailureAuditor, now func() time.Time, logger *slog.Logger,
) (*AdminTokenAuth, error) {
	if len(token.Reveal()) < minAdminTokenLength {
		return nil, errWeakAdminToken
	}
	if maxFailures <= 0 {
		maxFailures = defaultMaxAuthFailures
	}
	return &AdminTokenAuth{
		token: []byte(token.Reveal()), maxFailures: maxFailures, auditor: auditor, now: now, logger: logger,
		failuresByIP: map[string]failureWindow{},
	}, nil
}

// WriteUnauthorized answers 401 on the admin API.
func WriteUnauthorized(writeError ErrorWriter, w http.ResponseWriter, message string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="switchyard-admin"`)
	writeError(w, http.StatusUnauthorized, CodeUnauthorized, message)
}

// Check reports whether the request carries the admin token; if not, it has
// answered the request.
func (a *AdminTokenAuth) Check(writeError ErrorWriter, w http.ResponseWriter, r *http.Request) bool {
	address, now := clientIP(r), a.now()
	if wait := a.lockedFor(address, now); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(wait.Round(time.Second).Seconds())))
		writeError(w, http.StatusTooManyRequests, CodeTooManyAttempts, "too many failed attempts; try again later")
		return false
	}
	given, ok := strings.CutPrefix(r.Header.Get("Authorization"), bearerPrefix)
	if !ok || subtle.ConstantTimeCompare([]byte(given), a.token) != 1 {
		a.recordFailure(r.Context(), address, now)
		WriteUnauthorized(writeError, w, "a valid admin token is required")
		return false
	}
	return true
}

// lockedFor returns how long address stays locked out; 0 if it is not.
func (a *AdminTokenAuth) lockedFor(address string, now time.Time) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	window, ok := a.failuresByIP[address]
	if !ok || window.count < a.maxFailures {
		return 0
	}
	return max(window.since.Add(authFailureWindow).Sub(now), 0)
}

// recordFailure counts a bad token from address and audits it.
func (a *AdminTokenAuth) recordFailure(ctx context.Context, address string, now time.Time) {
	a.mu.Lock()
	window := a.failuresByIP[address]
	if now.Sub(window.since) >= authFailureWindow {
		window = failureWindow{since: now}
	}
	window.count++
	a.failuresByIP[address] = window
	if len(a.failuresByIP) > pruneFailuresOver {
		for tracked, old := range a.failuresByIP {
			if now.Sub(old.since) >= authFailureWindow {
				delete(a.failuresByIP, tracked)
			}
		}
	}
	a.mu.Unlock()

	// The audit outlives a client that hangs up.
	if err := a.auditor.RecordAuthFailure(context.WithoutCancel(ctx), address, now); err != nil {
		a.logger.ErrorContext(ctx, "audit failed admin login", slog.String("client_ip", address), slog.Any("error", err))
	}
	a.logger.WarnContext(ctx, "admin login failed", slog.String("client_ip", address))
}

// clientIP is the caller's IP from the connection, which httpserver has set
// behind a trusted proxy. Headers are not read here: anyone could send them
// to dodge the lockout.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
