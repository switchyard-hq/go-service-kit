// Package config loads a service's YAML configuration and defines the blocks
// every Switchyard service has: its name, log level, telemetry and server.
package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	// envProfile picks the config file (configuration-<profile>.yaml).
	envProfile = "PROFILE"
	// defaultProfile is used when PROFILE is unset.
	defaultProfile = "local"
	// pathFormat locates a profile's config file from the working directory.
	pathFormat = "resources/config/configuration-%s.yaml"
	// maxPort is the highest TCP port.
	maxPort = 65535

	defaultDrainTimeout      = 10 * time.Second
	defaultIdleTimeout       = 120 * time.Second
	defaultReadHeaderTimeout = 5 * time.Second
)

var (
	errInvalidCIDR      = errors.New("is not a CIDR, like 10.0.0.0/8")
	errInvalidDebugPort = errors.New("server.debug_port must be 0 (off) or a port other than server.port")
	errInvalidLevel     = errors.New("log.level must be debug, info, warn or error")
	errInvalidPort      = errors.New("server.port must be between 1 and 65535")
	errInvalidURL       = errors.New("must be an absolute http or https URL")
	errMissingName      = errors.New("service.name is required")
	errNegativeSetting  = errors.New("must not be negative")
	errUnexpectedArgs   = errors.New("unexpected arguments")
)

// CommonSettings is the blocks every service has. Embed it in the service's own
// configuration with the tag `yaml:",inline"`.
type CommonSettings struct {
	Service   Service   `yaml:"service"`
	Log       Log       `yaml:"log"`
	Telemetry Telemetry `yaml:"telemetry"`
	Server    Server    `yaml:"server"`
}

// Service names the service in logs, metrics and traces.
type Service struct {
	Name string `yaml:"name"`
}

// Log is the logging block.
type Log struct {
	Level string `yaml:"level"` // debug, info, warn or error; empty means info
}

// Telemetry is where traces and logs are sent, over OTLP/HTTP. An empty URL
// turns that signal off; metrics are scraped from /metrics.
type Telemetry struct {
	TracesURL string `yaml:"traces_url"` // e.g. http://tempo:4318/v1/traces
	LogsURL   string `yaml:"logs_url"`   // e.g. http://loki:3100/otlp/v1/logs
}

// Server is the HTTP server block. It has no write timeout: that would cut
// slow streams.
type Server struct {
	Port int `yaml:"port"` // TCP port, on every interface
	// DebugPort serves pprof, reachable only inside the network (never
	// published); zero turns it off.
	DebugPort         int           `yaml:"debug_port"`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"` // bounds slow clients; zero uses 5s
	IdleTimeout       time.Duration `yaml:"idle_timeout"`        // closes idle connections; zero uses 120s
	ShutdownDelay     time.Duration `yaml:"shutdown_delay"`      // not ready, still serving, before the drain
	DrainTimeout      time.Duration `yaml:"drain_timeout"`       // for requests in flight at shutdown; zero uses 10s
	// TrustedProxies are the CIDRs of proxies in front of the service (the
	// nginx edge); from them, X-Real-IP names the client. Empty: none.
	TrustedProxies []string `yaml:"trusted_proxies"`
}

// Load decodes into destination the file args name with -config, else the one of the
// PROFILE in the environment, and returns its path. Unknown keys are errors.
func Load(binary string, args []string, getenv func(string) string, destination any) (string, error) {
	profile := getenv(envProfile)
	if profile == "" {
		profile = defaultProfile
	}
	flags := flag.NewFlagSet(binary, flag.ContinueOnError)
	path := flags.String("config", fmt.Sprintf(pathFormat, profile), "path to the YAML config")
	if err := flags.Parse(args); err != nil {
		return "", fmt.Errorf("parse flags: %w", err)
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("%w: %v", errUnexpectedArgs, flags.Args())
	}
	return *path, loadYAML(*path, destination)
}

// CheckURL reports a value that is not an absolute http(s) URL; key names the
// setting in the error.
func CheckURL(key, value string) error {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("%s %q: %w", key, value, errInvalidURL)
	}
	return nil
}

// WithDefaults returns c with the settings the file left at zero filled in.
func (c CommonSettings) WithDefaults() CommonSettings {
	if c.Server.DrainTimeout == 0 {
		c.Server.DrainTimeout = defaultDrainTimeout
	}
	if c.Server.IdleTimeout == 0 {
		c.Server.IdleTimeout = defaultIdleTimeout
	}
	if c.Server.ReadHeaderTimeout == 0 {
		c.Server.ReadHeaderTimeout = defaultReadHeaderTimeout
	}
	return c
}

// Validate reports every invalid setting.
func (c CommonSettings) Validate() error {
	var errs []error
	if c.Service.Name == "" {
		errs = append(errs, errMissingName)
	}
	var level slog.Level
	if c.Log.Level != "" && level.UnmarshalText([]byte(c.Log.Level)) != nil {
		errs = append(errs, errInvalidLevel)
	}
	if c.Telemetry.TracesURL != "" {
		errs = append(errs, CheckURL("telemetry.traces_url", c.Telemetry.TracesURL))
	}
	if c.Telemetry.LogsURL != "" {
		errs = append(errs, CheckURL("telemetry.logs_url", c.Telemetry.LogsURL))
	}
	return errors.Join(append(errs, c.Server.validate()...)...)
}

// ProxyPrefixes parses TrustedProxies; Validate reports the malformed ones,
// which are left out here.
func (s Server) ProxyPrefixes() []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(s.TrustedProxies))
	for _, cidr := range s.TrustedProxies {
		if prefix, err := netip.ParsePrefix(cidr); err == nil {
			prefixes = append(prefixes, prefix.Masked())
		}
	}
	return prefixes
}

func (s Server) validate() []error {
	var errs []error
	if s.Port < 1 || s.Port > maxPort {
		errs = append(errs, errInvalidPort)
	}
	if s.DebugPort < 0 || s.DebugPort > maxPort || s.DebugPort == s.Port {
		errs = append(errs, errInvalidDebugPort)
	}
	for key, value := range map[string]time.Duration{
		"drain_timeout": s.DrainTimeout, "idle_timeout": s.IdleTimeout,
		"shutdown_delay": s.ShutdownDelay, "read_header_timeout": s.ReadHeaderTimeout,
	} {
		if value < 0 {
			errs = append(errs, fmt.Errorf("server.%s %w", key, errNegativeSetting))
		}
	}
	for _, cidr := range s.TrustedProxies {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			errs = append(errs, fmt.Errorf("server.trusted_proxies %q: %w", cidr, errInvalidCIDR))
		}
	}
	return errs
}

// loadYAML decodes the YAML file at path into destination; an empty file is valid.
func loadYAML(path string, destination any) error {
	data, err := os.ReadFile(path) //nolint:gosec // path comes from the operator's -config flag
	if err != nil {
		return fmt.Errorf("read config %s: %w", path, err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(destination); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("decode config %s: %w", path, err)
	}
	return nil
}
