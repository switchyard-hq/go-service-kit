package secret

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSecretName = "SY_TEST_SECRET"

// env returns a getenv backed by vars, so tests can run in parallel.
func env(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func writeSecretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestLoad_PrefersFileOverEnvVar(t *testing.T) {
	t.Parallel()
	getenv := env(map[string]string{testSecretName: "from-env", testSecretName + "_FILE": writeSecretFile(t, "abc\n")})
	loaded, err := Load(getenv, testSecretName)
	require.NoError(t, err)
	assert.Equal(t, "abc", loaded.Reveal())
}

func TestLoad_ErrorsOnUnreadableFile(t *testing.T) {
	t.Parallel()
	getenv := env(map[string]string{testSecretName + "_FILE": filepath.Join(t.TempDir(), "missing")})
	_, err := Load(getenv, testSecretName)
	assert.Error(t, err)
}

func TestLoad_ErrorsOnEmptyFile(t *testing.T) {
	t.Parallel()
	getenv := env(map[string]string{testSecretName + "_FILE": writeSecretFile(t, "  \n")})
	_, err := Load(getenv, testSecretName)
	assert.ErrorIs(t, err, ErrMissing)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return strings.Trim(string(data), `"`)
}

func TestValue_NeverPrintsValue(t *testing.T) {
	t.Parallel()
	secret := Value("hunter2")
	outputs := []string{
		secret.String(), fmt.Sprintf("%v", secret), fmt.Sprintf("%+v", secret),
		fmt.Sprintf("%#v", secret), secret.LogValue().String(), mustJSON(t, secret),
	}
	for _, got := range outputs {
		assert.Equal(t, Redacted, got)
	}
}
