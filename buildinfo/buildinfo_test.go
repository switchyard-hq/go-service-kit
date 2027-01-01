package buildinfo

import (
	"runtime/debug"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVersion(t *testing.T) {
	t.Parallel()
	assert.NotEmpty(t, Version())
	settings := []debug.BuildSetting{{Key: "GOOS", Value: "linux"}, {Key: "vcs.revision", Value: "abc123"}}
	assert.Equal(t, "abc123", revision(settings))
	assert.Equal(t, "dev", revision(nil))
}
