// Package kafka connects Switchyard services to Kafka and creates their topics.
package kafka

import (
	"context"
	"errors"
	"fmt"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

// Topic is a topic the service publishes to.
type Topic struct {
	Name       string
	Partitions int32 // how many; more lets more consumers share the load
	Replicas   int16 // copies of each partition; 1 for a single broker
}

// Connect opens a client on brokers and checks one answers. Consumers pass
// how they read as options. Close it when done.
func Connect(ctx context.Context, brokers []string, clientID string, options ...kgo.Opt) (*kgo.Client, error) {
	client, err := kgo.NewClient(append([]kgo.Opt{kgo.SeedBrokers(brokers...), kgo.ClientID(clientID)}, options...)...)
	if err != nil {
		return nil, fmt.Errorf("create kafka client: %w", err)
	}
	if err := client.Ping(ctx); err != nil {
		client.Close()
		return nil, fmt.Errorf("ping kafka: %w", err)
	}
	return client, nil
}

// NewProducer connects a producer. Records wait for every in-sync replica
// (acks=all) and the producer is idempotent, so a retry never writes a record
// twice. Close it when done.
func NewProducer(ctx context.Context, brokers []string, clientID string) (*kgo.Client, error) {
	return Connect(ctx, brokers, clientID, kgo.RequiredAcks(kgo.AllISRAcks()))
}

// EnsureTopic creates topic unless it exists. Topics are created by the
// service, not on first write, so their partitions and replicas are chosen.
func EnsureTopic(ctx context.Context, client *kgo.Client, topic Topic) error {
	response, err := kadm.NewClient(client).CreateTopic(ctx, topic.Partitions, topic.Replicas, nil, topic.Name)
	if err == nil {
		err = response.Err
	}
	if err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
		return fmt.Errorf("create kafka topic %s: %w", topic.Name, err)
	}
	return nil
}
