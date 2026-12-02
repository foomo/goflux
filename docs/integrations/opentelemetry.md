# OpenTelemetry

OpenTelemetry instrumentation is built into goflux transports, not added as middleware. Each transport creates a `Telemetry` instance and calls its recording methods around publish and process operations.

## Telemetry Struct

```go
func NewTelemetry(opts ...TelemetryOption) (*Telemetry, error)
```

Creates a `Telemetry` instance that holds an OTel tracer, meter, and propagator. Without options it reads from the current OTel globals, so callers that have already called `otel.SetTracerProvider` / `otel.SetMeterProvider` need not pass anything.

### Options

| Option | Default | Description |
|--------|---------|-------------|
| `WithTracerProvider(tp)` | `otel.GetTracerProvider()` | Sets the tracer provider |
| `WithMeterProvider(mp)` | `otel.GetMeterProvider()` | Sets the meter provider |
| `WithPropagator(p)` | `otel.GetTextMapPropagator()` | Sets the text-map propagator |
| `WithDestinationTemplate(fn)` | none | Maps subjects to low-cardinality templates for span names and metrics, see [Metric Cardinality](#metric-cardinality) |

```go
tel, err := goflux.NewTelemetry(
    goflux.WithTracerProvider(tp),
    goflux.WithMeterProvider(mp),
)
if err != nil {
    return err
}
```

## Recording Methods

`messagingconv` is `go.opentelemetry.io/otel/semconv/v1.41.0/messagingconv`.

### RecordPublish

```go
func (t *Telemetry) RecordPublish(ctx context.Context, subject string, system messagingconv.SystemAttr, fn func(context.Context) error) error
```

Opens a **producer** span (`SpanKindProducer`) named `send <subject>` (or `send <template>` when a destination template is derived), executes `fn`, then records duration and sent-message counter. The `system` attribute identifies the transport (e.g. `"nats"`, `"http"`).

### RecordProcess

```go
func (t *Telemetry) RecordProcess(ctx context.Context, subject string, system messagingconv.SystemAttr, fn func(context.Context) error, opts ...ProcessOption) error
```

Opens a **consumer** span (`SpanKindConsumer`) named `process <subject>` (or `process <template>` when a destination template is derived), executes `fn`, then records duration and consumed-message counter. Pass `WithRemoteSpanContext` to attach the producer span as a link for async transports, and `WithProcessMessageID` to record the received message ID.

### RecordFetch

```go
func (t *Telemetry) RecordFetch(ctx context.Context, subject string, system messagingconv.SystemAttr, count int, fn func(context.Context) error) error
```

Opens a **consumer** span (`SpanKindConsumer`) named `receive <subject>` (or `receive <template>` when a destination template is derived) for pull-based fetch operations. No built-in transport calls it; it is meant for custom transports that fetch in batches. Records the batch message count alongside the standard duration and counter metrics.

### RecordRequest

```go
func (t *Telemetry) RecordRequest(ctx context.Context, subject string, system messagingconv.SystemAttr, fn func(context.Context) error) error
```

Opens a **client** span (`SpanKindClient`) named `send <subject>` (or `send <template>` when a destination template is derived) for request-reply calls. Records duration and sent-message counter.

## Metrics

All metrics follow OpenTelemetry messaging semantic conventions.

| Metric | Kind | Description |
|--------|------|-------------|
| `messaging.client.sent.messages` | Counter | Messages published or requested |
| `messaging.client.consumed.messages` | Counter | Messages consumed or fetched |
| `messaging.client.operation.duration` | Histogram | Publish and request duration (s) |
| `messaging.process.duration` | Histogram | Handler processing and fetch duration (s) |
| `goflux.processor.ack.outcome` | Counter | Ack / nak / nak_with_delay / term outcomes per subject |

The `messaging.*` metrics carry `messaging.system`, `messaging.operation.name`, `messaging.destination.name` (subject) and `error.type`. `error.type` is empty on success and `error` on failure. `goflux.processor.ack.outcome` carries `goflux.ack.action`, the destination and `goflux.ack.error` (bool). With `WithDestinationTemplate`, every metric can carry `messaging.destination.template` instead of `messaging.destination.name`.

The publisher records one sent message and one operation duration per `Publish`. The subscriber records one consumed message and one process duration per handler call. `middleware.RetryAck` records one ack outcome per message:

<img src="../diagrams/metrics-flow.svg" alt="The publisher records messaging.client.sent.messages and messaging.client.operation.duration around each publish; the subscriber records messaging.client.consumed.messages and messaging.process.duration around each handler call; RetryAck records goflux.processor.ack.outcome">

`messaging.client.operation.duration` covers the whole `Publish` call, including encoding and, on JetStream, the wait for the PubAck. On HTTP it includes the subscriber's handler, because the publisher waits for the response. `messaging.process.duration` covers the handler and the middleware around it.

### Histogram Buckets {#histogram-buckets}

The duration histograms use seconds, but the OTel SDK's default buckets are `0, 5, 10, 25, … 10000`. With them, every operation under 5 s lands in the same bucket and percentiles are meaningless. Register a view with second-scale buckets on your meter provider:

```go
import sdkmetric "go.opentelemetry.io/otel/sdk/metric"

mp := sdkmetric.NewMeterProvider(
    sdkmetric.WithReader(reader),
    sdkmetric.WithView(sdkmetric.NewView(
        sdkmetric.Instrument{Name: "messaging.*.duration"},
        sdkmetric.Stream{Aggregation: sdkmetric.AggregationExplicitBucketHistogram{
            Boundaries: []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10},
        }},
    )),
)
```

Alternatively, use a base-2 exponential histogram (`sdkmetric.AggregationBase2ExponentialHistogram`) if your backend supports native histograms.

### Exported Series

With the OTel Prometheus exporter (or an OTLP pipeline that translates to classic Prometheus names), dots become underscores, counters get `_total` and second histograms get `_seconds`. A publisher and a JetStream subscriber with `RetryAck` on `orders.created` export:

```text
messaging_client_sent_messages_total{messaging_system="nats-jetstream",messaging_operation_name="send",messaging_destination_name="orders.created",error_type=""} 1042
messaging_client_operation_duration_seconds_bucket{messaging_system="nats-jetstream",messaging_operation_name="send",messaging_destination_name="orders.created",error_type="",le="0.005"} 998
messaging_client_operation_duration_seconds_sum{…} 1.73
messaging_client_operation_duration_seconds_count{…} 1042

messaging_client_consumed_messages_total{messaging_system="nats-jetstream",messaging_operation_name="receive",messaging_destination_name="orders.created",error_type=""} 1031
messaging_client_consumed_messages_total{messaging_system="nats-jetstream",messaging_operation_name="receive",messaging_destination_name="orders.created",error_type="error"} 11
messaging_process_duration_seconds_bucket{messaging_system="nats-jetstream",messaging_operation_name="process",messaging_destination_name="orders.created",error_type="",le="0.1"} 1020

goflux_processor_ack_outcome_total{goflux_ack_action="ack",messaging_destination_name="orders.created",goflux_ack_error="false"} 1031
goflux_processor_ack_outcome_total{goflux_ack_action="nak_with_delay",messaging_destination_name="orders.created",goflux_ack_error="false"} 9
goflux_processor_ack_outcome_total{goflux_ack_action="term",messaging_destination_name="orders.created",goflux_ack_error="false"} 2
```

Prometheus treats `error_type=""` like a missing label, so `error_type!=""` selects failures. With `WithDestinationTemplate`, replace `messaging_destination_name` with `messaging_destination_template` in the queries below.

### Example Queries {#example-queries}

Publish rate per subject:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-publish-rate.svg" alt="Publish rate per subject over one hour: orders.created about 120, payments.captured about 70 and orders.cancelled about 30 messages per second"></div>

```promql [PromQL]
sum by (messaging_destination_name) (
  rate(messaging_client_sent_messages_total[5m])
)
```

:::

Publish error ratio, e.g. a missing JetStream PubAck or an HTTP subscriber answering with an error status:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-publish-errors.svg" alt="Publish error ratio per subject: near 0 for all subjects, except payments.captured, which rises to about 3 percent between 12:40 and 12:44"></div>

```promql [PromQL]
sum by (messaging_destination_name) (rate(messaging_client_sent_messages_total{error_type!=""}[5m]))
/
sum by (messaging_destination_name) (rate(messaging_client_sent_messages_total[5m]))
```

:::

Handler throughput per subject:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-consume-rate.svg" alt="Handler throughput per subject: orders.created drops from about 120 to about 65 messages per second between 12:20 and 12:32, then rises to about 180 while it catches up"></div>

```promql [PromQL]
sum by (messaging_destination_name) (rate(messaging_client_consumed_messages_total[5m]))
```

:::

Handler failure ratio per subject:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-failure-ratio.svg" alt="Handler failure ratio per subject: below 0.5 percent, except orders.created, which rises to about 8 percent between 12:20 and 12:32"></div>

```promql [PromQL]
sum by (messaging_destination_name) (rate(messaging_client_consumed_messages_total{error_type!=""}[5m]))
/
sum by (messaging_destination_name) (rate(messaging_client_consumed_messages_total[5m]))
```

:::

p95 handler duration (needs second-scale [buckets](#histogram-buckets)):

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-p95-duration.svg" alt="p95 handler duration per subject: orders.created rises from about 45 ms to about 380 ms between 12:20 and 12:32; payments.captured stays at about 60 ms and orders.cancelled at about 25 ms"></div>

```promql [PromQL]
histogram_quantile(0.95,
  sum by (messaging_destination_name, le) (
    rate(messaging_process_duration_seconds_bucket[5m])
  )
)
```

:::

p99 publish latency per transport:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-p99-publish.svg" alt="p99 publish latency per transport: nats-jetstream stays at about 6 ms; http is about 22 ms and rises to about 80 ms between 12:40 and 12:44"></div>

```promql [PromQL]
histogram_quantile(0.99,
  sum by (messaging_system, le) (rate(messaging_client_operation_duration_seconds_bucket[5m]))
)
```

:::

Average handler duration, without buckets:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-avg-duration.svg" alt="Average handler duration per subject: orders.created rises from about 22 ms to about 130 ms between 12:20 and 12:32; payments.captured stays at about 30 ms and orders.cancelled at about 12 ms"></div>

```promql [PromQL]
sum by (messaging_destination_name) (rate(messaging_process_duration_seconds_sum[5m]))
/
sum by (messaging_destination_name) (rate(messaging_process_duration_seconds_count[5m]))
```

:::

Producer/consumer gap: a growing positive value means consumers fall behind (for one subscriber per subject; queue groups and fan-out change the ratio):

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-gap.svg" alt="Producer/consumer gap for orders.created: 0 until 12:20, about +55 messages per second until 12:32 while consumers fall behind, then about -60 while they catch up, then back to 0"></div>

```promql [PromQL]
sum by (messaging_destination_name) (rate(messaging_client_sent_messages_total[5m]))
-
sum by (messaging_destination_name) (rate(messaging_client_consumed_messages_total[5m]))
```

:::

For the JetStream backlog itself, use the NATS server metrics (consumer `num_pending`).

Ack outcomes by action. `ack` usually dwarfs the rest, so a stacked panel of the other outcomes shows retries and give-ups better:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-ack-outcomes.svg" alt="Outcomes other than ack per second, stacked per 2 minutes: about 2 naks per second, rising to about 5 between 12:40 and 12:44; nak_with_delay rises to about 6 and term to about 0.6 between 12:20 and 12:32"></div>

```promql [PromQL]
sum by (goflux_ack_action) (rate(goflux_processor_ack_outcome_total{goflux_ack_action!="ack"}[5m]))
```

:::

Messages given up on (`term`), worth an alert:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-term-alert.svg" alt="Terminated orders.created messages in the last 15 minutes: 0 until 12:21, rising to about 400 by 12:32, back to 0 at about 12:46; the alert fires while the value is above 0"></div>

```promql [PromQL]
sum by (messaging_destination_name) (increase(goflux_processor_ack_outcome_total{goflux_ack_action="term"}[15m])) > 0
```

:::

Failed ack calls, e.g. a connection lost while acking:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/query-ack-errors.svg" alt="Failed ack calls per second: 0, except about 1.8 between 12:50 and 12:53 while the connection is lost"></div>

```promql [PromQL]
sum by (goflux_ack_action) (rate(goflux_processor_ack_outcome_total{goflux_ack_error="true"}[5m]))
```

:::

## Metric Cardinality {#metric-cardinality}

Every distinct subject on a metric creates its own time series. Subjects that embed unbounded values, such as `orders.<id>.created`, therefore create one series per ID.

Consumer metrics record the subject passed to `Subscribe`, not each message's subject. A single wildcard subscription such as `orders.*.created` produces one series. The exception is `goflux.processor.ack.outcome`: `RetryAck` records each message's concrete subject, so bound it with `WithDestinationTemplate` and `RetryAckWithTelemetry`. Publishers only have the concrete subject, so use `WithDestinationTemplate` to map it to a template:

```go
tel, err := goflux.NewTelemetry(
    goflux.WithDestinationTemplate(func(subject string) string {
        parts := strings.Split(subject, ".")
        if len(parts) == 3 && parts[0] == "orders" {
            return "orders.*." + parts[2]
        }
        return "" // keep the concrete subject
    }),
)
```

- A non-empty result is recorded as `messaging.destination.template` in place of `messaging.destination.name`, never both.
- An empty result keeps `messaging.destination.name` for that call.
- Applies to metrics from `RecordPublish`, `RecordProcess`, `RecordFetch`, `RecordRequest` and `RecordAckOutcome`.
- `middleware.RetryAck` records ack outcomes through its own `Telemetry`; pass the transport's instance with `middleware.RetryAckWithTelemetry` so the same template applies.
- Also applies to span names: the same template replaces the subject in `{operation} {subject}` when one is derived. Span attributes always keep `messaging.destination.name` (the concrete subject) and additionally set `messaging.destination.template` when a template is derived — never dropping the concrete name.
- `fn` runs on every recorded operation and must be cheap and safe for concurrent use.

## Span Attributes

Spans follow OpenTelemetry messaging semantic conventions and are named `{operation} {subject}` — e.g. `send orders.created`, `process orders.created`, `receive orders.created` — or `{operation} {template}` when `WithDestinationTemplate` derives one, e.g. `send orders.*.created`. The following attributes are set:

| Attribute | Where | Notes |
|-----------|-------|-------|
| `messaging.system` | all spans | Transport id (`nats`, `nats-jetstream`, `http`, `go_channel`) |
| `messaging.destination.name` | all spans | Subject, always the concrete value |
| `messaging.destination.template` | when a destination template is derived | Low-cardinality template; set alongside, not instead of, `messaging.destination.name` |
| `messaging.operation.name` | all spans | `send` / `process` / `receive` |
| `messaging.operation.type` | all spans | `send` / `process` / `receive` |
| `messaging.message.body.size` | network transport spans (not channel) | Encoded payload size (bytes) |
| `messaging.message.id` | publish & request spans when `WithMessageID` is set; process spans when the received message has an ID | Message ID (`Nats-Msg-Id` on NATS) |
| `messaging.batch.message_count` | `RecordFetch` spans | Pull batch size |
| `messaging.consumer.group.name` | NATS / JetStream consumer spans | Queue group (NATS) or durable/consumer name (JetStream) |
| `goflux.reply.body.size` | request-reply legs | Reply payload size (bytes); a dedicated key so it does not overwrite the request's `messaging.message.body.size` |
| `goflux.reply.subject` | NATS requester | Subject the reply was received on |
| `goflux.ack.action` | process spans with `middleware.RetryAck` | `ack` / `nak` / `nak_with_delay` / `term` |
| `goflux.ack.delivery_count` | process spans with `middleware.RetryAck`, failed messages | Transport-reported delivery count; omitted when the transport does not report one |
| `goflux.message.duplicate` | JetStream publish spans | `true` when the stream dropped the message as a duplicate of a stored `Nats-Msg-Id` |

## Context Propagation

goflux provides three propagation methods on `Telemetry` for different transport semantics.

### InjectContext

```go
func (t *Telemetry) InjectContext(ctx context.Context, carrier propagation.TextMapCarrier)
```

Called on the **publish side** to inject the current span context into transport headers (NATS headers, HTTP headers). The NATS, JetStream and HTTP transports call this automatically during `Publish`. The in-process channel transport has no wire headers: it passes the publish span context with the message and links the process span to it.

### ExtractContext (synchronous transports)

```go
func (t *Telemetry) ExtractContext(ctx context.Context, carrier propagation.TextMapCarrier) context.Context
```

Extracts the remote span context from the carrier and returns a context with the remote span as **parent**. Used by synchronous transports like HTTP where a parent-child relationship is appropriate.

### ExtractSpanContext (asynchronous transports)

```go
func (t *Telemetry) ExtractSpanContext(ctx context.Context, carrier propagation.TextMapCarrier) trace.SpanContext
```

Extracts the remote span context **without** injecting it as parent. Returns the `SpanContext` to be used with `WithRemoteSpanContext` as a span **link**. Used by NATS and JetStream where the consumer is temporally decoupled from the producer.

### Span Links vs Parent-Child

Asynchronous messaging transports (NATS, JetStream) use **span links** to correlate producer and consumer spans. The consumer span becomes a root span linked to the producer, rather than a child of it. This is the correct approach because the consumer may run seconds, minutes, or hours after the producer, making a parent-child relationship misleading for latency analysis.

Synchronous transports (HTTP) use **parent-child** relationships because the producer blocks until the consumer responds.

```go
// Async transport (NATS/JetStream) -- extract as link
sc := tel.ExtractSpanContext(ctx, carrier)
err := tel.RecordProcess(ctx, subject, system, handler,
    goflux.WithRemoteSpanContext(sc),
)

// Sync transport (HTTP) -- extract as parent
ctx = tel.ExtractContext(ctx, carrier)
err := tel.RecordProcess(ctx, subject, system, handler)
```

### What a Trace Looks Like {#trace-shapes}

NATS, JetStream and the channel transport produce **two traces**. The publishing service's trace ends with the `send` producer span. The consuming service starts a new trace with the `process` consumer span as root, which links back to the producer span. Spans the handler creates, including publishes from `pipe` or `RetryPublisher`, are children of the `process` span:

<img src="../diagrams/trace-link.svg" alt="Two traces: in the checkout trace, POST /checkout contains the producer span send orders.created; in the fulfilment trace, the root consumer span process orders.created contains send shipments.requested and links back to the producer span">

Most trace viewers (Jaeger, Grafana Tempo, Honeycomb) show the link on the span and let you jump to the other trace. A JetStream redelivery creates a further `process` trace that links to the same producer span, so one producer span can have several linked consumer traces.

HTTP produces **one trace**. The `process` span is a child of the `send` span, and the `send` span lasts until the handler returns:

<img src="../diagrams/trace-parent.svg" alt="One trace: POST /checkout contains the producer span send orders.created, which contains the consumer span process orders.created because the HTTP publisher waits for the handler">

If you wrap the publisher's `http.Client` or the subscriber's `http.ServeMux` with `otelhttp`, its client and server spans sit between `send` and `process`.

A failed handler sets the `process` span status to `Error` and records the error as an exception event. With `middleware.RetryAck`, the span also carries `goflux.ack.action` and, on failure, `goflux.ack.delivery_count`. `pipe` operators add the events `pipe.map_error`, `pipe.publish_error` and `pipe.dead_letter` and the attributes `pipe.type`, `pipe.filtered` and `pipe.items_published` to the `process` span.

### Example Trace Queries {#trace-queries}

[TraceQL](https://grafana.com/docs/tempo/latest/traceql/) examples for Grafana Tempo. Other backends support the same filters on span attributes.

Failed handlers on a subject:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-failed.svg" alt="Three process orders.created consumer spans with status error, each with its error message"></div>

```text [TraceQL]
{ kind = consumer && span.messaging.destination.name = "orders.created" && status = error }
```

:::

Slow handlers:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-slow.svg" alt="Three process consumer spans longer than 500 ms: 1.24 s, 640 ms and 512 ms"></div>

```text [TraceQL]
{ kind = consumer && span.messaging.operation.name = "process" && duration > 500ms }
```

:::

Every publish and process span of one message, by message ID:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-message-id.svg" alt="Spans of message ORD-1042 across two traces: the producer span send orders.created, a process span that nak'ed with delay, and the redelivered process span that acked"></div>

```text [TraceQL]
{ span.messaging.message.id = "ORD-1042" }
```

:::

Messages that were nak'ed after at least three deliveries:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-nak.svg" alt="Three process spans nak'ed after 3 or more deliveries, with their action and delivery count"></div>

```text [TraceQL]
{ span.goflux.ack.action =~ "nak.*" && span.goflux.ack.delivery_count >= 3 }
```

:::

Messages given up on:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-term.svg" alt="Two process spans with goflux.ack.action term, one after 5 deliveries and one for an invalid order on the first delivery"></div>

```text [TraceQL]
{ span.goflux.ack.action = "term" }
```

:::

Publishes JetStream dropped as duplicates:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-duplicate.svg" alt="Two send orders.created producer spans with goflux.message.duplicate true, from retries that JetStream dropped"></div>

```text [TraceQL]
{ kind = producer && span.goflux.message.duplicate = true }
```

:::

Messages a pipe passed to its dead-letter observer:

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-dead-letter.svg" alt="Two process spans with a pipe.dead_letter event, each with the reason"></div>

```text [TraceQL]
{ event:name = "pipe.dead_letter" }
```

:::

JetStream handlers that published further messages, using the structural operator `>>` (descendant):

::: code-group

<div class="vp-block active" data-title="Example"><img src="../diagrams/traceql-relay.svg" alt="Two consumer traces where process orders.created has the descendant producer span send shipments.requested"></div>

```text [TraceQL]
{ kind = consumer && span.messaging.system = "nats-jetstream" } >> { kind = producer }
```

:::

## Message ID {#message-id}

goflux supports an opt-in message ID with the semantics of the NATS `Nats-Msg-Id` header: it identifies one message, so create it once per message and reuse it only for retries. It is sent with the message and attached to spans.

```go
// Set before publishing
ctx = goflux.WithMessageID(ctx, nuid.Next())
pub.Publish(ctx, "orders.created", event)

// Read in a handler
id := msg.ID
```

- Sent as `Nats-Msg-Id` on NATS and JetStream and as `X-Message-ID` (`goflux.MessageIDHeader`) on HTTP; the channel transport passes it with the message
- JetStream drops a message whose ID it stored within the stream's `Duplicates` window; the publish returns nil and its span gets `goflux.message.duplicate`
- Attached as `messaging.message.id` span attribute on publish and process spans
- Purely opt-in: if not set, no header or attribute is added
- Not inherited: subscribers expose the received ID as `msg.ID` and never put it into the handler context, so messages published from the handler carry no ID unless the handler sets one. To publish with the same ID, use [`middleware.ForwardMessageID`](/middleware/#forwardmessageid). Request-reply responders record the request ID on the process span only.
- Correlation across messages comes from trace context or a `Header`, not from the message ID

## Transport System Attributes

Each transport declares a system attribute used in metrics and spans:

| Transport | System Attribute |
|-----------|-----------------|
| `transport/channel` | `go_channel` |
| `transport/nats` | `nats` |
| `transport/jetstream` | `nats-jetstream` |
| `transport/http` | `http` |
