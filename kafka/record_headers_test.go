package kafka_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/switchyard-hq/go-service-kit/kafka"
)

func TestRecordHeaders_SetReplacesAndKeysLists(t *testing.T) {
	t.Parallel()
	record := &kgo.Record{Headers: []kgo.RecordHeader{{Key: "request_id", Value: []byte("req-1")}}}
	carrier := kafka.RecordHeaders{Record: record}
	carrier.Set("traceparent", "a")
	carrier.Set("traceparent", "b")
	assert.Equal(t, "b", carrier.Get("traceparent"))
	assert.Empty(t, carrier.Get("missing"))
	assert.Equal(t, []string{"request_id", "traceparent"}, carrier.Keys())
}
