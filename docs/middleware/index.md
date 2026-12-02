# Middleware

Middleware wraps a `Handler[T]` to add cross-cutting behaviour such as rate-limiting, deduplication, or observability side-effects.

## Middleware[T] Type

```go
type Middleware[T any] func(Handler[T]) Handler[T]
```

A middleware receives the next handler in the chain and returns a new handler that typically calls the original after (or instead of) running its own logic.

## Chain

`Chain` composes multiple middleware left-to-right. The first middleware in the list becomes the outermost wrapper.

```go
func Chain[T any](mws ...Middleware[T]) Middleware[T]
```

`Chain(a, b)(h)` is equivalent to `a(b(h))` -- `a` runs first, then `b`, then `h`.

## Built-in Middleware

::: tip Stream Processing
For stream-processing operators like concurrency limiting, deduplication, throttling, skip/take, and peek, use [goflow](https://github.com/foomo/goflow) via `bridge.ToStream`. See [Pipeline Operators](/pipeline/) for the bridge functions.
:::

### AutoAck

```go
func AutoAck[T any]() Middleware[T]
```

Acknowledges messages automatically based on the handler result: `nil` error triggers `Ack()`, non-nil error triggers `Nak()`. Messages without an acker (fire-and-forget transports like channels and core NATS) are passed through as-is.

```go
autoAcked := middleware.AutoAck[Event]()(handler)
```

### RetryAck

```go
func RetryAck[T any](policy RetryPolicy, opts ...RetryAckOption) Middleware[T]

type RetryPolicy func(err error, delivery goflux.Delivery) RetryDecision
```

Acknowledges messages based on the handler result and a `RetryPolicy`. A `nil` error triggers `Ack()`. On a non-nil error, the policy returns a `RetryDecision` whose `Action` selects the call:

| Action | Call |
|--------|------|
| `RetryNak` | `Nak()` -- immediate redelivery |
| `RetryNakWithDelay` | `NakWithDelay(decision.Delay)` |
| `RetryTerm` | `Term()` -- no further redelivery |

The policy receives `msg.Delivery()`, which is the zero value when the transport does not report delivery metadata. Messages without an acker are passed through as-is.

Two policies are built in. Both terminate errors marked with `goflux.ErrNonRetryable`:

- `NewRetryPolicy(delay)` -- naks every other error with a fixed delay.
- `NewBackoffRetryPolicy(initial, maxDelay, opts...)` -- naks with `initial * factor^(NumDelivered-1)`, capped at `maxDelay`. `WithBackoffFactor(f)` sets the factor (default 2). `BackoffRetryPolicyWithMaxDeliveries(n)` terminates the message after `n` deliveries.

```go
handler := goflux.Chain[Event](
	middleware.RetryAck[Event](
		middleware.NewBackoffRetryPolicy(time.Second, 5*time.Minute,
			middleware.BackoffRetryPolicyWithMaxDeliveries(10),
		),
		middleware.RetryAckWithTelemetry(tel),
	),
)(handler)
```

Each outcome is recorded as the `goflux.ack.action` span attribute and the `goflux.processor.ack.outcome` metric. Pass the transport's `Telemetry` with `RetryAckWithTelemetry` so its destination template also bounds the metric's cardinality. On JetStream, create the subscriber with `WithManualAck()`; see [Pull Consumer](/guide/patterns/pull-consumer).

### KeepAlive

```go
func KeepAlive[T any](interval time.Duration) Middleware[T]
```

Calls `msg.InProgress()` every `interval` while the handler runs, so long-running handlers (imports, batch jobs) are not redelivered when they exceed the transport's ack timeout (JetStream `AckWait`). Choose an interval well below the timeout. The heartbeat stops before the handler's result is returned, so place it inside `AutoAck`/`RetryAck`:

```go
handler := goflux.Chain[Event](
	middleware.RetryAck[Event](middleware.NewBackoffRetryPolicy(time.Second, 5*time.Minute)),
	middleware.KeepAlive[Event](10*time.Second),
)(importHandler)
```

`NewBackoffRetryPolicy` grows the nak delay with `msg.Delivery().NumDelivered`; see [Pull Consumer](/guide/patterns/pull-consumer).

### InjectHeader

```go
func InjectHeader[T any]() Middleware[T]
```

Injects the message's full `Header` into the context via `WithHeader`. Downstream code can read it with `HeaderFromContext`. No transport does this automatically; the pipe operators do it for their own publishes.

```go
withHeader := middleware.InjectHeader[Event]()(handler)
// handler can now use goflux.HeaderFromContext(ctx)
```

### ForwardMessageID

```go
func ForwardMessageID[T any]() Middleware[T]
```

Puts the received `msg.ID` into the context via `WithMessageID`, so messages published from the handler carry the same ID. Transports never forward the ID on their own. Use this with pipe's `WithMiddleware` (or `WithMapMiddleware` for `NewMap` and `NewFlatMap`) to forward message IDs across pipe stages. Forward them only into a different JetStream stream.

::: warning JetStream deduplication
The message ID is the `Nats-Msg-Id`. A forwarded message that lands in the same JetStream stream as the received one is dropped as a duplicate within the stream's `Duplicates` window. `pipe.NewFlatMap` derives `<id>-<index>` per item, so its items are stored.
:::

```go
handler := pipe.New[Event](pub,
    pipe.WithMiddleware(
        middleware.ForwardMessageID[Event](),
    ),
)
```

## Composing with Chain

Use `Chain` to stack multiple middleware into a single wrapper:

::: code-group

<div class="vp-block active" data-title="Diagram"><img src="../diagrams/middleware-chain.svg" alt="Chain(AutoAck, ForwardMessageID)(handler): m1 passes AutoAck, then ForwardMessageID, then the handler; nil returns through both and AutoAck acks"></div>

```go [Code]
handler := goflux.Chain[Event](
    middleware.AutoAck[Event](),
    middleware.ForwardMessageID[Event](),
)(func(ctx context.Context, msg goflux.Message[Event]) error {
    return processEvent(ctx, msg.Payload)
})
```

:::

Execution order: `AutoAck` runs first (outermost), then `ForwardMessageID`, then the inner handler. Errors propagate back through each layer in reverse order.

## Writing Custom Middleware

A custom middleware is any function that matches `func(Handler[T]) Handler[T]`. Wrap the next handler and add your logic before or after calling it:

```go
func LogDuration[T any]() goflux.Middleware[T] {
    return func(next goflux.Handler[T]) goflux.Handler[T] {
        return func(ctx context.Context, msg goflux.Message[T]) error {
            start := time.Now()
            err := next(ctx, msg)
            slog.InfoContext(ctx, "handler completed",
                slog.String("subject", msg.Subject),
                slog.Duration("duration", time.Since(start)),
                slog.Any("error", err),
            )
            return err
        }
    }
}
```

Use it like any built-in middleware:

```go
handler := goflux.Chain[Event](
    LogDuration[Event](),
    middleware.AutoAck[Event](),
)(myHandler)
```

::: tip
Keep middleware focused on a single concern. Compose multiple small middleware with `Chain` rather than building one large wrapper.
:::
