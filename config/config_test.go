package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serviceConfiguration is a service's own configuration, as services embed CommonSettings.
type serviceConfiguration struct {
	CommonSettings `yaml:",inline"`

	Brokers []string `yaml:"brokers"`
}

func noEnv(string) string { return "" }

// load loads content from a file, as -config names it.
func load(t *testing.T, content string) (serviceConfiguration, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	var loaded serviceConfiguration
	source, err := Load("test", []string{"-config", path}, noEnv, &loaded)
	if err == nil {
		assert.Equal(t, path, source)
	}
	return loaded, err
}

func TestLoad_ReadsTheSharedBlocksBesideTheServicesOwn(t *testing.T) {
	t.Parallel()
	loaded, err := load(t, "service: {name: ledger}\nserver: {port: 8080, idle_timeout: 3s}\nbrokers: [a]\n")
	require.NoError(t, err)
	assert.Equal(t, "ledger", loaded.Service.Name)
	assert.Equal(t, []string{"a"}, loaded.Brokers)

	server := loaded.WithDefaults().Server
	assert.Equal(t, 3*time.Second, server.IdleTimeout, "a setting in the file wins over its default")
	assert.Equal(t, defaultDrainTimeout, server.DrainTimeout)
	assert.Equal(t, defaultReadHeaderTimeout, server.ReadHeaderTimeout)
}

func TestLoad_RefusesUnknownKeysButNotAnEmptyFile(t *testing.T) {
	t.Parallel()
	_, err := load(t, "servce: {name: typo}\n")
	require.ErrorContains(t, err, "servce")
	_, err = load(t, "")
	require.NoError(t, err)
}

func TestLoad_PicksTheProfilesFile(t *testing.T) {
	t.Parallel()
	for profile, file := range map[string]string{"": "configuration-local.yaml", "prod": "configuration-prod.yaml"} {
		_, err := Load("test", nil, func(string) string { return profile }, &serviceConfiguration{})
		require.ErrorIs(t, err, os.ErrNotExist)
		require.ErrorContains(t, err, file)
	}
}

func TestLoad_RefusesUnexpectedArguments(t *testing.T) {
	t.Parallel()
	_, err := Load("test", []string{"serve"}, noEnv, &serviceConfiguration{})
	require.ErrorIs(t, err, errUnexpectedArgs)
	_, err = Load("test", []string{"-unknown"}, noEnv, &serviceConfiguration{})
	require.Error(t, err)
}

func TestBase_Validate(t *testing.T) {
	t.Parallel()
	valid := func() CommonSettings {
		return CommonSettings{
			Service: Service{Name: "ledger"},
			Server:  Server{Port: 8080, TrustedProxies: []string{"10.0.0.0/8"}},
		}
	}
	require.NoError(t, valid().Validate())
	tests := map[string]struct {
		invalidate func(*CommonSettings)
		want       string
	}{
		"no name":       {func(settings *CommonSettings) { settings.Service.Name = "" }, "service.name"},
		"unknown level": {func(settings *CommonSettings) { settings.Log.Level = "loud" }, "log.level"},
		"relative traces URL": {
			invalidate: func(settings *CommonSettings) { settings.Telemetry.TracesURL = "tempo" },
			want:       "telemetry.traces_url",
		},
		"logs URL not http": {
			invalidate: func(settings *CommonSettings) { settings.Telemetry.LogsURL = "ftp://loki" },
			want:       "telemetry.logs_url",
		},
		"no port": {func(settings *CommonSettings) { settings.Server.Port = 0 }, "server.port"},
		"same debug port": {
			invalidate: func(settings *CommonSettings) { settings.Server.DebugPort = 8080 },
			want:       "server.debug_port",
		},
		"negative drain": {
			invalidate: func(settings *CommonSettings) { settings.Server.DrainTimeout = -1 },
			want:       "server.drain_timeout",
		},
		"malformed proxy": {
			invalidate: func(settings *CommonSettings) { settings.Server.TrustedProxies = []string{"edge"} },
			want:       "server.trusted_proxies",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			settings := valid()
			test.invalidate(&settings)
			assert.ErrorContains(t, settings.Validate(), test.want)
		})
	}
}

func TestServer_ProxyPrefixes(t *testing.T) {
	t.Parallel()
	server := Server{TrustedProxies: []string{"172.28.0.5/24", "malformed"}}
	assert.Equal(t, []netip.Prefix{netip.MustParsePrefix("172.28.0.0/24")}, server.ProxyPrefixes())
}
