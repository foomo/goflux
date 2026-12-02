# Migrating to v0.12

v0.12 contains breaking changes. goflux is pre-1.0, so they ship in a minor release.

## Message ID follows NATS `Nats-Msg-Id` semantics

The message ID set with `goflux.WithMessageID` is now the NATS message ID. It identifies one message: create it once per message and reuse it only when retrying that publish. Entity or correlation IDs belong in a `Header`.

- **NATS and JetStream send the ID as `Nats-Msg-Id`** instead of `X-Message-ID`. HTTP still sends `X-Message-ID`. Subscribers read only the new header, so upgrade publishers and subscribers together; until then, `msg.ID` is empty across versions.
- **JetStream deduplicates on it.** A stream drops a message whose ID it stored within `StreamConfig.Duplicates` (default 2 minutes). `jetstream.Publisher.Publish` returns nil for the dropped duplicate, like a retry that succeeds, and marks the publish span with `goflux.message.duplicate`. A stream that captures subjects published through the core `nats.Publisher` drops duplicates the same way, but core publish has no ack, so nothing reports it. Code that published distinct events with one ID (for example `order.ID`) now loses every event after the first; give each event its own ID.
- **Subscribers set `msg.ID`** and no longer put the received ID into the handler context, so a handler's publishes do not inherit it (JetStream would drop them as duplicates). `goflux.MessageID(ctx)` in a handler returns `""`; read `msg.ID` instead.
- **`middleware.InjectMessageID` is removed.** Transports never put the ID into `msg.Header`, so it had nothing to read. Use `middleware.ForwardMessageID` to publish with the received ID; `pipe.NewFlatMap` then derives `<id>-<index>` per item.
- **`Telemetry.RecordProcess` reads the received ID from `goflux.WithProcessMessageID`** instead of `MessageID(ctx)`. Custom transports pass it explicitly.
- Request-reply responders record the request ID on the process span only.

```go
// Before
ctx = goflux.WithMessageID(ctx, order.ID) // one ID for every event about the order
id := goflux.MessageID(ctx)               // in a handler

// After
ctx = goflux.WithMessageID(ctx, nuid.Next()) // one ID per message, reused only on retry
id := msg.ID                                 // in a handler
```

To publish with the received ID, forward it explicitly:

```go
handler := pipe.New[Event](pub,
    pipe.WithMiddleware(middleware.ForwardMessageID[Event]()),
)
```

See [Message ID](/integrations/opentelemetry#message-id).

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

## `Header.Get` matches keys exactly

`goflux.Header.Get` no longer falls back to a case-insensitive match. Keys are case-sensitive, as in `nats.Header`. HTTP canonicalizes keys on the wire (`X-Tenant-ID` arrives as `X-Tenant-Id`), so a handler behind the HTTP transport that reads a non-canonical key now gets `""`. Use canonical keys such as `X-Tenant-Id` for headers that cross HTTP. See [Headers](/guide/patterns/headers#http).
