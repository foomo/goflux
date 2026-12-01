package jetstream

import (
	"context"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// NewStream returns a JetStream instance for nc and creates the stream
// described by cfg, or updates it if it already exists.
//
// Use it for local development, tests and single-instance tools. In
// production, provision streams and consumers externally (for example with
// NACK on Kubernetes): get the instance with jetstream.New and look up
// consumers with jetstream.JetStream.Consumer.
func NewStream(ctx context.Context, nc *nats.Conn, cfg jetstream.StreamConfig, opts ...jetstream.JetStreamOpt) (jetstream.JetStream, error) {
	js, err := jetstream.New(nc, opts...)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if _, err := js.CreateOrUpdateStream(ctx, cfg); err != nil {
		return nil, err
	}

	return js, nil
}
