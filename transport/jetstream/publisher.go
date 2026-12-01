package jetstream

import (
	"context"
	"errors"
	"fmt"

	"github.com/foomo/goencode"
	"github.com/foomo/goflux"
	gsemconv "github.com/foomo/goflux/semconv"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"
)

// Publisher publishes encoded messages to a JetStream stream.
type Publisher[T any] struct {
	js      jetstream.JetStream
	encoder goencode.Encoder[T, []byte]
	tel     *goflux.Telemetry
}

// NewPublisher returns a Publisher that publishes via js, encoding each
// value with encoder. subject must map to a stream configured to accept it,
// e.g. via [DefaultStreamConfig] or [WorkQueueStreamConfig].
func NewPublisher[T any](js jetstream.JetStream, encoder goencode.Encoder[T, []byte], opts ...Option) *Publisher[T] {
	cfg := applyOpts(opts)

	return &Publisher[T]{js: js, encoder: encoder, tel: cfg.tel}
}

// Publish encodes v and publishes it to subject, waiting for the stream to
// persist the message before returning.
//
// A message ID from [goflux.WithMessageID] is sent as the Nats-Msg-Id header.
// The stream drops a message whose ID it stored within its
// jetstream.StreamConfig.Duplicates window (default 2 minutes); such a
// publish returns nil, like a retry that succeeds, and the publish span gets
// the goflux.message.duplicate attribute.
func (p *Publisher[T]) Publish(ctx context.Context, subject string, v T) error {
	return p.tel.RecordPublish(ctx, subject, system, func(ctx context.Context) error {
		b, err := p.encoder(v)
		if err != nil {
			return errors.Join(goflux.ErrPublish, goflux.ErrEncode, fmt.Errorf("jetstream: %w", err))
		}

		trace.SpanFromContext(ctx).SetAttributes(
			semconv.MessagingMessageBodySize(len(b)),
			semconv.MessagingOperationTypeSend,
		)

		msg := nats.NewMsg(subject)
		msg.Data = b
		msg.Header = make(nats.Header)

		p.tel.InjectContext(ctx, jetstreamHeaderCarrier{Headers: msg.Header})

		if id := goflux.MessageID(ctx); id != "" {
			msg.Header.Set(jetstream.MsgIDHeader, id)
		}

		if h := goflux.HeaderFromContext(ctx); h != nil {
			for k, vs := range h {
				for _, v := range vs {
					msg.Header.Add(gofluxHeaderPrefix+k, v)
				}
			}
		}

		ack, err := p.js.PublishMsg(ctx, msg)
		if err != nil {
			return errors.Join(goflux.ErrPublish, goflux.ErrTransport, fmt.Errorf("jetstream: %w", err))
		}

		if ack.Duplicate {
			trace.SpanFromContext(ctx).SetAttributes(gsemconv.MessageDuplicate(true))
		}

		return nil
	})
}

// Close is a no-op. The caller owns the jetstream.JetStream handle and the
// underlying *nats.Conn.
func (p *Publisher[T]) Close() error { return nil }
