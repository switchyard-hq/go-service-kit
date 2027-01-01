package kafka

import (
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
)

// RecordHeaders carries trace context in a record's headers, so the consumer's
// work joins the trace of the request that made the record.
type RecordHeaders struct{ Record *kgo.Record }

var _ propagation.TextMapCarrier = RecordHeaders{}

// Get returns the value of the header key, or "".
func (h RecordHeaders) Get(key string) string {
	for _, header := range h.Record.Headers {
		if header.Key == key {
			return string(header.Value)
		}
	}
	return ""
}

// Set sets the header key, replacing any value it had.
func (h RecordHeaders) Set(key, value string) {
	for i, header := range h.Record.Headers {
		if header.Key == key {
			h.Record.Headers[i].Value = []byte(value)
			return
		}
	}
	h.Record.Headers = append(h.Record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

// Keys lists the record's header keys.
func (h RecordHeaders) Keys() []string {
	keys := make([]string, 0, len(h.Record.Headers))
	for _, header := range h.Record.Headers {
		keys = append(keys, header.Key)
	}
	return keys
}
