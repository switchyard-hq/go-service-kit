package kafka

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
)

func TestConnect_ReportsWhyItFailed(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := NewProducer(ctx, []string{"127.0.0.1:1"}, "test")
	require.ErrorContains(t, err, "ping kafka", "no broker there")
	_, err = Connect(ctx, []string{"127.0.0.1:1"}, "test", kgo.ConsumerGroup(""), kgo.DisableAutoCommit())
	require.ErrorContains(t, err, "create kafka client", "a commit setting needs a group")
}
