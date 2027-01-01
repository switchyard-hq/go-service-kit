package postgrespool

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/switchyard-hq/go-service-kit/secret"
)

func TestOpen_BadDSNHidesThePassword(t *testing.T) {
	t.Parallel()
	_, err := Open(t.Context(), secret.Value("postgres://user:hunter2@host:notaport/db"), Size{MaxConns: 1})
	require.ErrorIs(t, err, errBadDSN)
	assert.NotContains(t, err.Error(), "hunter2")
}
