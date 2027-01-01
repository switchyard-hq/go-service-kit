// Package secret loads credentials and keeps them out of logs.
package secret

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// Redacted is printed wherever a secret value would otherwise appear.
const Redacted = "[REDACTED]"

// errMissing reports that a required secret is not set or is empty.
var errMissing = errors.New("missing secret")

// Value is a credential that prints as [REDACTED]; Reveal returns the value.
type Value string

// Reveal returns the secret value.
func (s Value) Reveal() string { return string(s) }

// String implements fmt.Stringer and hides the value.
func (s Value) String() string { return Redacted }

// GoString implements fmt.GoStringer and hides the value.
func (s Value) GoString() string { return Redacted }

// LogValue implements slog.LogValuer and hides the value.
func (s Value) LogValue() slog.Value { return slog.StringValue(Redacted) }

// MarshalJSON hides the value when a struct holding a Value is encoded,
// e.g. a config logged with slog's JSON handler.
func (s Value) MarshalJSON() ([]byte, error) { return []byte(`"` + Redacted + `"`), nil }

// Load reads envName, or the file named by <envName>_FILE (Docker
// secrets), trimmed; empty is an error. Pass os.Getenv as getenv.
func Load(getenv func(string) string, envName string) (Value, error) {
	if path := getenv(envName + "_FILE"); path != "" {
		data, err := os.ReadFile(path) //nolint:gosec // path is set by the operator's Compose file
		if err != nil {
			return "", fmt.Errorf("read secret %s from file: %w", envName, err)
		}
		return requireNonEmpty(envName, string(data))
	}
	return requireNonEmpty(envName, getenv(envName))
}

func requireNonEmpty(name, value string) (Value, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s: %w", name, errMissing)
	}
	return Value(value), nil
}
