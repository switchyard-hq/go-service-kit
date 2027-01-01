//go:build integration

package kafka

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/switchyard-hq/go-service-kit/containertest"
)

func TestProducer_WritesToAnEnsuredTopic(t *testing.T) {
	t.Parallel()
	broker, err := containertest.StartKafka(t.Context(), 0)
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Stop(context.WithoutCancel(t.Context())) })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	producer, err := NewProducer(ctx, []string{broker.Addr}, "test")
	require.NoError(t, err)
	t.Cleanup(producer.Close)
	topic := Topic{Name: "switchyard.test.v1", Partitions: 3, Replicas: 1}
	require.NoError(t, EnsureTopic(ctx, producer, topic))
	require.NoError(t, EnsureTopic(ctx, producer, topic), "an existing topic is fine")
	require.Error(t, EnsureTopic(ctx, producer, Topic{Name: "no spaces", Partitions: 1, Replicas: 1}))
	require.NoError(t, producer.ProduceSync(ctx, &kgo.Record{Topic: topic.Name, Value: []byte("one")}).FirstErr())

	consumer, err := Connect(ctx, []string{broker.Addr}, "test",
		kgo.ConsumeTopics(topic.Name), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	require.NoError(t, err)
	t.Cleanup(consumer.Close)
	fetches := consumer.PollFetches(ctx)
	require.NoError(t, fetches.Err())
	require.Len(t, fetches.Records(), 1)
	assert.Equal(t, "one", string(fetches.Records()[0].Value))
}
