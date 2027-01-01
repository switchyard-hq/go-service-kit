//go:build integration

package postgrespool

import (
	"context"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/switchyard-hq/go-service-kit/secret"
)

// TestMigrate_ReplicasStartingTogether: replicas starting at once on an empty
// database migrate it exactly once; the others wait on the lock, then find
// nothing left to do. So does a restart.
func TestMigrate_ReplicasStartingTogether(t *testing.T) {
	t.Parallel()
	container, err := postgres.Run(t.Context(), "postgres:19-alpine", postgres.BasicWaitStrategies())
	testcontainers.CleanupContainer(t, container)
	require.NoError(t, err)
	dsn, err := container.ConnectionString(t.Context(), "sslmode=disable")
	require.NoError(t, err)
	migrations := fstest.MapFS{
		"0001_teams.sql": {Data: []byte("-- +goose Up\nCREATE TABLE teams (id int);\n")},
		"0002_keys.sql":  {Data: []byte("-- +goose Up\nCREATE TABLE keys (id int);\n")},
	}
	migrate := func(ctx context.Context) (int, error) {
		pool, err := Open(ctx, secret.Value(dsn), Size{MaxConns: 2})
		if err != nil {
			return 0, err
		}
		defer pool.Close()
		return Migrate(ctx, pool, migrations)
	}

	const replicas = 4
	applied := make([]int, replicas)
	errs := make([]error, replicas)
	var started sync.WaitGroup
	for i := range replicas {
		started.Go(func() { applied[i], errs[i] = migrate(t.Context()) })
	}
	started.Wait()
	total := 0
	for i := range replicas {
		require.NoError(t, errs[i])
		total += applied[i]
	}
	assert.Equal(t, len(migrations), total, "each migration ran once")

	again, err := migrate(t.Context())
	require.NoError(t, err)
	assert.Zero(t, again, "every migration is already recorded")
}

func TestOpen_UnreachableServer(t *testing.T) {
	t.Parallel()
	_, err := Open(t.Context(), "postgres://u:p@127.0.0.1:1/db?connect_timeout=1", Size{MaxConns: 1})
	require.ErrorContains(t, err, "ping postgres")
}
