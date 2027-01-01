package httpapi

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/switchyard-hq/go-service-kit/secret"
)

// minServiceTokenLength keeps the shared service token unguessable.
const minServiceTokenLength = 32

// errWeakServiceToken means the configured service token is too short to resist guessing.
var errWeakServiceToken = errors.New("service token must be at least 32 characters")

// ServiceAuth guards an internal API: only other Switchyard services, which
// share the service token, may call it. The edge never routes /internal/,
// so this is the second lock, not the only one.
type ServiceAuth struct {
	token []byte
}

// NewServiceAuth returns the guard for token.
func NewServiceAuth(token secret.Value) (*ServiceAuth, error) {
	if len(token.Reveal()) < minServiceTokenLength {
		return nil, errWeakServiceToken
	}
	return &ServiceAuth{token: []byte(token.Reveal())}, nil
}

// Guard answers 401 invalid_service_token unless the request carries the
// service token as a bearer token. The comparison takes the same time
// whatever was sent, and the token is never logged.
func (a *ServiceAuth) Guard(writeError ErrorWriter, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		given, ok := strings.CutPrefix(r.Header.Get("Authorization"), bearerPrefix)
		if !ok || subtle.ConstantTimeCompare([]byte(given), a.token) != 1 {
			writeError(w, http.StatusUnauthorized, codeInvalidServiceToken, "a valid service token is required")
			return
		}
		next(w, r)
	}
}
