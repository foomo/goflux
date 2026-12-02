package nats

import (
	"context"
	"errors"
	"fmt"

	"github.com/foomo/goencode"
	"github.com/foomo/goflux"
	"github.com/nats-io/nats.go"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"
)

// Publisher publishes encoded messages over NATS core.
type Publisher[T any] struct {
	conn    *nats.Conn
	encoder goencode.Encoder[T, []byte]
	tel     *goflux.Telemetry
}

// NewPublisher returns a Publisher that publishes over conn, encoding each
// value with encoder.
func NewPublisher[T any](conn *nats.Conn, encoder goencode.Encoder[T, []byte], opts ...Option) *Publisher[T] {
	cfg := applyOpts(opts)

	return &Publisher[T]{conn: conn, encoder: encoder, tel: cfg.tel}
}

// Publish encodes v and publishes it to subject. NATS core delivery is
// fire-and-forget: a nil error only means the message was handed to the
// client library, not that any subscriber received it.
func (p *Publisher[T]) Publish(ctx context.Context, subject string, v T) error {
	return p.tel.RecordPublish(ctx, subject, system, func(ctx context.Context) error {
		b, err := p.encoder(v)
		if err != nil {
			return errors.Join(goflux.ErrPublish, goflux.ErrEncode, fmt.Errorf("nats: %w", err))
		}

		trace.SpanFromContext(ctx).SetAttributes(
			semconv.MessagingMessageBodySize(len(b)),
		)

		msg := nats.NewMsg(subject)
		msg.Data = b
		msg.Header = make(nats.Header)

		p.tel.InjectContext(ctx, natsHeaderCarrier{Headers: msg.Header})

		if id := goflux.MessageID(ctx); id != "" {
			msg.Header.Set(nats.MsgIdHdr, id)
		}

		if h := goflux.HeaderFromContext(ctx); h != nil {
			for k, vs := range h {
				for _, v := range vs {
					msg.Header.Add(gofluxHeaderPrefix+k, v)
				}
			}
		}

		if err := p.conn.PublishMsg(msg); err != nil {
			return errors.Join(goflux.ErrPublish, goflux.ErrTransport, fmt.Errorf("nats: %w", err))
		}

		return nil
	})
}

// Close is a no-op. The caller owns the *nats.Conn and is responsible for
// draining or closing it.
func (p *Publisher[T]) Close() error { return nil }
