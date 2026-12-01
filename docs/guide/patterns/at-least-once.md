# At-Least-Once Delivery

At-least-once delivery guarantees that a message is processed at least one time. If the handler fails, the message is redelivered. This pattern is supported by the JetStream transport, which uses NATS JetStream's acknowledgment protocol under the hood.

## Auto-Ack (Default)

By default, the JetStream subscriber manages acknowledgments automatically:

- Handler returns `nil` -- the message is **acked** (not redelivered to this consumer; only WorkQueue or Interest retention also removes it from the stream).
- Handler returns a non-nil `error` -- the message is **naked** (scheduled for redelivery).

::: code-group

<div class="vp-block active" data-title="Diagram"><img src="../../diagrams/at-least-once.svg" alt="The handler acks m1; it fails on m2, JetStream gets a nak and redelivers m2, then the handler acks it"></div>

```go [Code]
package main

import (
	"context"
	"fmt"
	"log"

	json "github.com/foomo/goencode/json/v1"
	"github.com/foomo/goflux"
	gofluxjs "github.com/foomo/goflux/transport/jetstream"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type Event struct {
	ID   string
	Kind string
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	nc, _ := nats.Connect(nats.DefaultURL)
	defer nc.Drain()

	js, _ := jetstream.New(nc)
	stream, _ := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:     "EVENTS",
		Subjects: []string{"events.>"},
	})
	consumer, _ := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		Durable: "processor",
	})

	codec := json.NewCodec[Event]()
	sub := gofluxjs.NewSubscriber[Event](consumer, codec.Decode)

	// nil return = ack, non-nil return = nak (automatic).
	_ = sub.Subscribe(ctx, "events.>", func(ctx context.Context, msg goflux.Message[Event]) error {
		fmt.Printf("processing %s\n", msg.Payload.ID)
		return process(msg.Payload)
	})
}

func process(_ Event) error { return nil }
```

:::

## Manual Ack

For fine-grained control, enable manual acknowledgment with `gofluxjs.WithManualAck()`. The handler is then responsible for calling one of the ack methods on every message.

::: code-group

<div class="vp-block active" data-title="Diagram"><img src="../../diagrams/manual-ack.svg" alt="With WithManualAck the handler acks m1; it naks m2 with a 5s delay, JetStream redelivers m2 after the delay and the handler acks it; it terminates m3, which is not redelivered"></div>

```go [Code]
sub := gofluxjs.NewSubscriber[Event](consumer, codec.Decode, gofluxjs.WithManualAck())

_ = sub.Subscribe(ctx, "events.>", func(ctx context.Context, msg goflux.Message[Event]) error {
	if err := process(msg.Payload); err != nil {
		// Transient error: redeliver after a delay.
		return msg.NakWithDelay(5 * time.Second)
	}
	return msg.Ack()
})
```

:::

### Acknowledgment Methods

| Method | Behavior |
|--------|----------|
| `msg.Ack()` | Confirm successful processing. The consumer does not redeliver it; WorkQueue or Interest retention also removes it from the stream. |
| `msg.Nak()` | Signal failure. Message is redelivered immediately. |
| `msg.NakWithDelay(d)` | Signal failure with a redelivery delay hint. Use for transient errors (e.g., downstream timeout) to avoid tight retry loops. Falls back to `Nak()` if the transport does not support delayed redelivery. |
| `msg.Term()` | Terminate processing. Message will **not** be redelivered. Use for poison messages that can never succeed (e.g., malformed payload, business rule violation). Falls back to `Ack()` if the transport does not support terminal rejection. |

### Checking Acker Support

`msg.HasAcker()` returns `true` when the message carries acknowledgment controls (JetStream). For fire-and-forget transports (channel, NATS core) it returns `false`, and all ack methods are safe no-ops.

## AutoAck Middleware

If you switch a subscriber to manual ack but want auto-ack behavior for part of the handler chain, use the `middleware.AutoAck` middleware:

```go
import (
	"github.com/foomo/goflux"
	"github.com/foomo/goflux/middleware"
)

handler := middleware.AutoAck[Event]()(func(ctx context.Context, msg goflux.Message[Event]) error {
	// nil = ack, non-nil = nak — same as the default subscriber behavior.
	return process(msg.Payload)
})
```

`AutoAck` is a standard `Middleware[T]` and composes with `Chain`.

## Publish Deduplication

JetStream drops a message whose ID it already saw within `StreamConfig.Duplicates` (default 2 minutes). Set the ID with `goflux.WithMessageID`; the publisher sends it as `Nats-Msg-Id`. A retried publish with the same ID is then stored once, returns nil, and marks its span with `goflux.message.duplicate`.

The ID identifies one message. Create it once per message and reuse it only for retries of that publish. An entity ID such as `order.ID` would drop every later event about the same order.

::: code-group

<div class="vp-block active" data-title="Diagram"><img src="../../diagrams/dedup.svg" alt="The publisher sends m1, retries m1 with the same message ID, then sends m2; JetStream drops the second m1 as a duplicate, so the handler gets m1 and m2 once"></div>

```go [Code]
ctx = goflux.WithMessageID(ctx, nuid.Next()) // github.com/nats-io/nuid

// A retry after a timeout reuses the ID, so the stream stores the message once.
_ = pub.Publish(ctx, "events.order", order)
```

:::

See [JetStream behavior](/transports/jetstream#behavior) for forwarding IDs from a handler.

## When to Use

- **Business-critical events** -- order processing, payment notifications, audit logs.
- **Idempotent handlers** -- at-least-once means duplicates are possible; handlers should be idempotent.
- **Workflows with retry** -- combine `NakWithDelay` for transient failures and `Term` for dead-letter scenarios.
