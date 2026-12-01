# Migrating to v0.12

v0.12 contains breaking changes. goflux is pre-1.0, so they ship in a minor release.

## Received message ID moved to `Message.ID`

Subscribers no longer put the received message ID into the handler context. They set `msg.ID` instead, the same way `msg.Header` carries received headers. Publishers still read the outgoing ID from `goflux.WithMessageID(ctx)`.

Before, every publish from a handler inherited the received ID. On JetStream the ID is also the `Nats-Msg-Id`, so a handler publishing into the same stream was silently deduplicated.

This change compiles without errors: `goflux.MessageID(ctx)` in a handler now returns `""`.

```go
// Before
id := goflux.MessageID(ctx)

// After
id := msg.ID
```

To publish with the received ID, forward it explicitly:

```go
handler := pipe.New[Event](pub,
    pipe.WithMiddleware(middleware.ForwardMessageID[Event]()),
)
```

Request-reply responders record the request ID on the process span only. See [Message ID](/integrations/opentelemetry#message-id).

## `goflux.consumer.lag` gauge removed

The gauge only covered the channel transport and reported at most `bufSize` buffered messages. There is no direct replacement. A full buffer blocks the publisher, which shows as rising `messaging.client.operation.duration` for the subject (across all its subscribers, so it does not identify which one is slow); `messaging.process.duration` per subject shows slow handlers. For JetStream backlog, use the server's consumer metrics (`num_pending`, `num_ack_pending`).

Removed: `Telemetry.RegisterLag`, `gofluxconv.ConsumerLag` / `gofluxconv.NewConsumerLag` and `channel.Subscriber.Len`. `channel.NewSubscriber` no longer returns an error, because nothing in it can fail:

```go
// Before
sub, err := channel.NewSubscriber(bus, 16)

// After
sub := channel.NewSubscriber(bus, 16)
```

## `Message` JSON key `nats` renamed to `subject`

`Message.Subject` was serialized under the misnamed key `"nats"`. It is now `"subject"`, and `Message` gained an `"id"` key for `Message.ID`. Transports send only the payload, so this only affects code that stores or sends whole `Message` values as JSON.

Decoding still accepts the old `"nats"` key, so stored messages load unchanged. Older versions cannot read the new `"subject"` key, so upgrade readers before writers.
