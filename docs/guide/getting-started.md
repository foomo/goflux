# Getting Started

## Prerequisites

- **Go 1.27** or later

## Installation

Install the core library. It includes the in-process channel transport (`transport/channel`) and the HTTP transport (`transport/http`):

```sh
go get github.com/foomo/goflux
```

The NATS transports are separate modules:

```sh
go get github.com/foomo/goflux/transport/nats       # NATS core
go get github.com/foomo/goflux/transport/jetstream  # NATS JetStream
```

## Fire-and-Forget with Channels

The channel transport has zero external dependencies -- no broker, no network. It is a good starting point and useful for tests.

::: code-group

<div class="vp-block active" data-title="Diagram"><img src="../diagrams/publish-subscribe.svg" alt="The publisher sends m1, m2, m3 through the transport on orders.created; the subscriber&#39;s handler receives each one"></div>

```go [Code]
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/foomo/goflux"
	"github.com/foomo/goflux/transport/channel"
)

type OrderEvent struct {
	OrderID string
	Status  string
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Create the in-process bus, publisher, and subscriber.
	bus := channel.NewBus[OrderEvent]()
	pub := channel.NewPublisher(bus)
	sub := channel.NewSubscriber(bus, 8) // bufSize controls backpressure

	// Define a handler -- same signature regardless of transport.
	received := make(chan struct{})
	handler := func(ctx context.Context, msg goflux.Message[OrderEvent]) error {
		fmt.Printf("received: subject=%s order=%s status=%s\n",
			msg.Subject, msg.Payload.OrderID, msg.Payload.Status)
		close(received)
		return nil
	}

	// Subscribe blocks, so run it in a goroutine. SubscribeWithReady signals
	// once the subscription is live -- do not synchronise with time.Sleep.
	done := make(chan struct{})
	ready := make(chan struct{})
	go func() {
		defer close(done)
		_ = sub.SubscribeWithReady(ctx, "orders", handler, func() { close(ready) })
	}()

	// Wait until the subscription is established.
	<-ready

	// Publish a message.
	if err := pub.Publish(ctx, "orders", OrderEvent{
		OrderID: "ORD-42",
		Status:  "confirmed",
	}); err != nil {
		panic(err)
	}

	// Publish returns once the message is buffered; wait for the handler.
	<-received
	cancel()
	<-done
	// Output: received: subject=orders order=ORD-42 status=confirmed
}
```

:::

The handler is a `goflux.Handler[OrderEvent]` -- a function with the signature `func(ctx context.Context, msg goflux.Message[T]) error`. This signature is the same for every transport.

## Swapping to NATS

The handler does not change. Only the import and constructor differ:

::: code-group

<div class="vp-block active" data-title="Diagram"><img src="../diagrams/channel-vs-nats.svg" alt="With channels, m1 stays a Go value inside one process. With NATS, the publisher encodes m1, the NATS server delivers the bytes to every subscribing service, and each service decodes m1"></div>

```go [Code]
package main

import (
	"context"
	"fmt"

	"github.com/foomo/goflux"
	gofluxnats "github.com/foomo/goflux/transport/nats"
	jsoncodec "github.com/foomo/goencode/json/v1"
	"github.com/nats-io/nats.go"
)

type OrderEvent struct {
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Connect to NATS -- caller owns the connection.
	conn, err := nats.Connect(nats.DefaultURL)
	if err != nil {
		panic(err)
	}
	defer conn.Drain()

	// Create publisher and subscriber with a JSON encoder/decoder.
	codec := jsoncodec.NewCodec[OrderEvent]()
	pub := gofluxnats.NewPublisher(conn, codec.Encode)
	sub := gofluxnats.NewSubscriber(conn, codec.Decode)

	// Same handler as before -- no transport-specific code.
	received := make(chan struct{})
	handler := func(ctx context.Context, msg goflux.Message[OrderEvent]) error {
		fmt.Printf("received: %s %s\n", msg.Payload.OrderID, msg.Payload.Status)
		close(received)
		return nil
	}

	// Core NATS drops messages that have no matching subscriber, silently. Wait
	// for readiness before publishing, or this message can be lost.
	ready := make(chan struct{})
	go func() {
		_ = sub.SubscribeWithReady(ctx, "orders", handler, func() { close(ready) })
	}()
	<-ready

	_ = pub.Publish(ctx, "orders", OrderEvent{OrderID: "ORD-42", Status: "confirmed"})
	<-received
}
```

:::

See [Subscriber Readiness](./core-concepts.md#subscriber-readiness) for why this matters and what the guarantee covers.

Network transports take a `goencode.Encoder[T, []byte]` for publishers and a `goencode.Decoder[T, []byte]` for subscribers. A `goencode.Codec[T, []byte]` provides both as `.Encode` and `.Decode` method values. Encoders and decoders are function types, composable via `goencode.PipeEncoder` / `goencode.PipeDecoder`. The `goencode` library provides codecs for JSON, Protocol Buffers, and other formats.

## Other Transports

- **[JetStream](../transports/jetstream.md)** -- NATS JetStream with ack/nak/term, pull consumers, and durable subscriptions. Use when you need at-least-once delivery.
- **[HTTP](../transports/http.md)** -- HTTP POST publisher and `http.ServeMux`-based subscriber. Also supports request-reply.

## What's Next

- [Core Concepts](./core-concepts.md) -- understand every core type and the design rules
- [Fire & Forget](./patterns/fire-and-forget.md) -- the simplest messaging pattern in detail
- [At-Least-Once](./patterns/at-least-once.md) -- acknowledgment-based delivery with JetStream
