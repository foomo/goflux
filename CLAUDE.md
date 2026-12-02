# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Module

```
github.com/foomo/goflux
```

Multi-module workspace — `transport/nats/`, `transport/jetstream/` and `bridge/` have their own `go.mod`;
`transport/channel/` and `transport/http/` are packages in the root module. Use `go work` (auto-initialized by `make`).

## Commands

```sh
make check          # tidy + generate + actionlint + lint.fix + test.race + audit (full CI flow)
make test           # go test -tags=safe -shuffle=on across all modules
make test.race      # tests with -race
make lint           # golangci-lint across all modules
make lint.fix       # golangci-lint --fix
make tidy           # go mod tidy across all modules + go work sync
make audit          # trivy vulnerability scan
```

Run a single test:

```sh
go test -tags=safe -run TestName ./...
```

Run tests in a submodule:

```sh
cd transport/nats && go test -tags=safe -v ./...
```

Build tag `-tags=safe` is required (configured in `.golangci.yaml`).

## Toolchain (managed by mise)

mise installs: golangci-lint, lefthook, trivy, bun (for docs). Run `mise install` or just `make` (auto-triggers).

## Git Conventions

Enforced by lefthook pre-commit and commit-msg hooks:

- **Branch names**: must start with `feature/` or `fix/`
- **Commit messages**: Conventional Commits format — `type(scope?): subject` (max 50 chars in subject). Types:
  `build|chore|ci|docs|feat|fix|perf|refactor|style|test|sec|wip|revert`
- **Pre-commit**: runs `golangci-lint fmt` on staged `.go` files and `golangci-lint run --new --fast-only`

## Architecture

goflux is a generic, transport-agnostic pub/sub messaging library. Business logic is written against core interfaces;
transports are swapped without touching handler code.

### Core Interfaces (root package)

- `Publisher[T]` — publishes typed messages to a subject
- `Subscriber[T]` — subscribes to a subject, dispatches decoded `Message[T]` to a `Handler[T]`
- `Handler[T]` — `func(ctx context.Context, msg Message[T]) error`
- `Message[T]` — carries `Subject` (routing key) and `Payload T` (always fully decoded, no raw bytes)
- `Topic[T]` — convenience struct embedding both Publisher and Subscriber

### Transports

| Package                | Transport           | Notes                                                                                                                          |
|------------------------|---------------------|--------------------------------------------------------------------------------------------------------------------------------|
| `transport/channel/`   | In-process channels | Root module. `Bus[T]` broker, backpressure by blocking, no codec needed                                                        |
| `transport/nats/`      | NATS core           | Own `go.mod`. Wraps `*nats.Conn`, publisher takes `goencode.Encoder[T, []byte]`, subscriber takes `goencode.Decoder[T, []byte]`, no ack/nack |
| `transport/jetstream/` | NATS JetStream      | Own `go.mod`. Pull consumers only, ack/nak/term, `WithManualAck`, `WithConsumeOpts`, `WithConsumeErrHandler`; message ID sent as `Nats-Msg-Id` (dedup) |
| `transport/http/`      | HTTP POST           | Root module. Publisher POSTs to `{baseURL}/{subject}`, Subscriber exposes `http.ServeMux` (does not own listener)              |
| `bridge/`              | goflow stream       | Own `go.mod`, isolates goflow dependency from root module                                                                      |

Network transports take `goencode.Encoder[T, []byte]` for publishers and `goencode.Decoder[T, []byte]` for subscribers.
Both are function types from `github.com/foomo/goencode`, composable via `PipeEncoder`/`PipeDecoder`. A
`goencode.Codec[T, []byte]` provides both as `.Encode`/`.Decode` method values. Requester/Responder still take full
`Codec` params.

### Pipeline Operators (`pipe/` subpackage)

Handler factories that compose `Handler[T]` and `Publisher[T]`:

- `pipe.New[T]` — forward messages through optional filter to a publisher
- `pipe.NewMap[T, U]` — transform T→U before publishing
- `pipe.NewFlatMap[T, U]` — expand T into []U, publish each individually
- Options: `WithFilter`, `WithDeadLetter`, `WithMiddleware` (and `WithMapFilter`, `WithMapDeadLetter`,
  `WithMapMiddleware` for map variants)
- Error semantics: filter rejection returns nil (ack), map/publish errors return to transport
- OTel: span events (`pipe.dead_letter`, `pipe.publish_error`, `pipe.map_error`) and attributes (`pipe.type`,
  `pipe.filtered`, `pipe.items_published`) on existing transport span

### Adapters

- `ToChan[T]` (root package) — bridge subscriber to `<-chan Message[T]`; does not return until the subscription is
  established (uses `SubscribeWithReady` internally), so `bridge.ToStream` inherits the same guarantee
- `bridge.ToStream[T]` / `bridge.FromStream[T]` (`bridge/` submodule) — bridge to/from `goflow.Stream[Message[T]]`
- `BindPublisher[T]` / `BindSubscriber[T]` / `BindTopic[T]` — fixed-subject wrappers
- `RetryPublisher[T]` — publish retry with backoff; `WithRetryable` limits retries to selected errors

Stream-processing operators (fan-out, fan-in, round-robin, filter, map, distinct, skip, take, throttle, peek) are
provided by `github.com/foomo/goflow` — use `bridge.ToStream` to bridge.

### Middleware (`middleware/` subpackage)

`Middleware[T]` type, `PublisherMiddleware[T]` type, and `Chain[T]` live in the root package. Messaging-specific
middleware lives in `github.com/foomo/goflux/middleware`:

- `middleware.AutoAck[T]()` — ack on nil error, nak on non-nil
- `middleware.RetryAck[T](policy)` — retry-policy-aware ack (nak/nak-with-delay/term based on error and
  `msg.Delivery()`); `NewBackoffRetryPolicy` grows the delay with `Delivery.NumDelivered`
- `middleware.KeepAlive[T](interval)` — periodic `msg.InProgress()` for long-running handlers (place inside RetryAck)
- `middleware.InjectHeader[T]()` — inject `msg.Header` into context
- `middleware.ForwardMessageID[T]()` — opt-in: put the received `msg.ID` into ctx so publishes carry it

### Telemetry

OTel is built into transports, not added as middleware. Each transport holds a `*Telemetry` instance: `NewTelemetry(opts...)`
reads OTel globals unless overridden by `WithTracerProvider` / `WithMeterProvider` / `WithPropagator`;
`DefaultTelemetry(tel)` falls back to it (then to `NewNoopTelemetry()`) when a transport is given nil.

- Transports call `RecordPublish()` / `RecordProcess()` directly
- Metrics follow `messaging.*` semconv naming; goflux-specific ones use `goflux.*`
- Tests isolate by passing their own providers via `WithTracerProvider` / `WithMeterProvider`
- `WithDestinationTemplate(fn)` maps subjects to `messaging.destination.template` on metrics and span names, to bound
  cardinality; span attributes always keep `messaging.destination.name` (the concrete subject) alongside it
- New transports must call `RecordPublish`/`RecordProcess` and declare a `system` var

### Context Propagation

- NATS, JetStream and HTTP transports automatically propagate OTel trace context via transport headers (W3C Trace
  Context); the channel transport passes the span context and message ID with the message
- `Telemetry.InjectContext(ctx, carrier)` / `Telemetry.ExtractContext(ctx, carrier)` — use the Telemetry's propagator
  (the global one unless `WithPropagator` is set)
- `WithMessageID(ctx, id)` / `MessageID(ctx)` — opt-in message ID for outgoing publishes with NATS `Nats-Msg-Id`
  semantics (one ID per message, reused only on retry). Sent as `Nats-Msg-Id` on NATS/JetStream and `X-Message-ID` on
  HTTP; attached as `messaging.message.id` span attribute. JetStream drops duplicates within the stream's `Duplicates`
  window: `Publish` returns nil and sets `goflux.message.duplicate` on the span. Subscribers expose the received ID as
  `Message.ID` (like `Header`) and never put it into the handler ctx, so publishes from a handler do not inherit it.
  Transports pass it to `RecordProcess` via `WithProcessMessageID`; responders record it on the span only.
  `pipe.NewFlatMap` derives `<id>-<index>` per item
- New transports crossing process boundaries should call `InjectContext` on publish and `ExtractContext` on subscribe

### Goroutine Management

Uses `github.com/foomo/gofuncy` for goroutine lifecycle management with built-in OTel observability. Production code
uses `gofuncy.StartWithReady` (`ToChan`) and `gofuncy.GoWithCancel` (`KeepAlive`). Tests use `gofuncy.Start`/
`gofuncy.StartWithReady` for synchronization. All calls should include `gofuncy.WithName()` for tracing labels.

## Key Design Rules

- `Subscribe` blocks until ctx is cancelled or a terminal error ends it (e.g. a deleted JetStream ephemeral consumer) —
  run in a goroutine
- `ReadySubscriber[T]` adds `SubscribeWithReady(ctx, subject, handler, ready)`. Every transport implements it; the
  package-level `SubscribeWithReady` helper falls back to `Subscribe` (calling `ready()` first) for third-party
  subscribers. `ready` fires at most once, only on successful registration, never after the call returns
  (the fallback breaks this: it fires `ready` even if `Subscribe` then fails). An error after `ready` means the
  subscription was lost later (e.g. a deleted ephemeral JetStream consumer) or cleanup on cancel failed (e.g. NATS
  unsubscribe on a closed connection). Sequence
  publishes on it — never on `time.Sleep`. NATS and HTTP `Responder` have the analogous `ServeWithReady`
- Transport constructors do not own connections — caller connects and closes
- `Close` is a no-op on all transports; the caller owns connections and inner publishers
- Non-nil error from handler signals failure; semantics are transport-specific
- `Bus[T]` is internal to `transport/channel/` — not a cross-cutting interface
