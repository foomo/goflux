# HTTP Transport

Package `github.com/foomo/goflux/transport/http`

The HTTP transport sends messages as HTTP POST requests and receives them via an `*http.ServeMux`. The subscriber does not own a listener -- the caller mounts the mux on any `http.Server`.

## Interfaces

| Interface | Implemented |
|-----------|-------------|
| `Publisher[T]` | Yes |
| `Subscriber[T]` | Yes |
| `Requester[Req, Resp]` | Yes |
| `Responder[Req, Resp]` | Yes |

## Publisher

```go
func NewPublisher[T any](baseURL string, encoder goencode.Encoder[T, []byte], client *http.Client, opts ...PublisherOption) *Publisher[T]
```

`Publish` encodes the value and POSTs it to `{baseURL}/{subject}`. OTel context is injected into HTTP headers via the standard W3C `propagation.HeaderCarrier`. goflux context headers are sent as `X-Goflux-{key}` HTTP headers.

If `client` is nil, a default `*http.Client` with a 10-second timeout is used. A non-2xx response is treated as an error.

`Close` is a no-op.

## Subscriber

```go
func NewSubscriber[T any](decoder goencode.Decoder[T, []byte], opts ...SubscriberOption) *Subscriber[T]
```

`Subscribe` registers a handler for `POST {basePath}/{subject}` on the subscriber's internal `*http.ServeMux`, then blocks until the context is cancelled. The subscriber offers these ways to integrate with an HTTP server:

- **`Subscribe`** -- registers the route and blocks. Use when running in a goroutine alongside the server.
- **`SubscribeWithReady(ctx, subject, handler, ready)`** -- same, but invokes `ready` once the route is registered on the mux.
- **`Handler(subject, handler)`** -- returns an `http.HandlerFunc` for the subject, allowing direct registration on an external mux.
- **`Mux()`** -- returns the internal `*http.ServeMux` on which `Subscribe` registers routes. Mount it on your server.

::: warning
`ready` reports **mux registration only**. This Subscriber does not own a listener, so it cannot report that the HTTP server is accepting connections. Callers that need that must additionally synchronize on their own server startup.
:::

`Close` is a no-op. Shutdown is handled by the outer `http.Server`.

### Response Codes

| Code | Meaning |
|------|---------|
| 204 | Handler returned nil (success) |
| 400 | Request body decode failure |
| 405 | Method other than POST |
| 413 | Body exceeds `MaxBodySize` |
| 500 | Handler returned an error |

## Requester

```go
func NewRequester[Req, Resp any](
    baseURL string,
    reqCodec goencode.Codec[Req, []byte],
    respCodec goencode.Codec[Resp, []byte],
    client *http.Client,
    opts ...PublisherOption,
) *Requester[Req, Resp]
```

`Request` encodes the request, POSTs it to `{baseURL}/{subject}`, reads the response body, and decodes it. If `client` is nil, a default `*http.Client` with a 10-second timeout is used.

`Close` is a no-op.

## Responder

```go
func NewResponder[Req, Resp any](
    reqCodec goencode.Codec[Req, []byte],
    respCodec goencode.Codec[Resp, []byte],
    opts ...SubscriberOption,
) *Responder[Req, Resp]
```

`Serve` registers the handler for `POST {basePath}/{subject}` and blocks until the context is cancelled. The responder decodes the incoming request body, passes it to the `goflux.RequestHandler[Req, Resp]`, encodes the response, and writes it back with `Content-Type: application/json` and status 200.

`ServeWithReady` behaves like `Serve` but calls `ready` once the route is registered on the mux. Use it when a request follows right after `Serve` starts; otherwise the request can get a 404. `ready` reports mux registration only, not that your HTTP server accepts connections.

`Mux()` returns the underlying `*http.ServeMux` for mounting on an HTTP server.

`Close` is a no-op.

## Options

### Publisher and Requester Options

| Option | Description |
|--------|-------------|
| `WithPublisherTelemetry(t *goflux.Telemetry)` | Sets the OTel telemetry instance. A default is created from OTel globals if not provided. |

### Subscriber and Responder Options

| Option | Description |
|--------|-------------|
| `WithTelemetry(t *goflux.Telemetry)` | Sets the OTel telemetry instance. A default is created from OTel globals if not provided. |
| `WithMaxBodySize(n int64)` | Maximum request body size. Requests exceeding this limit receive 413. Default: 1 MiB. |
| `WithBasePath(path string)` | Prefix for all registered routes. Default: empty string. |

## Behavior

- **Caller owns the server** -- the subscriber and responder expose a mux or handler; they do not start a listener. Mount them on your own `http.Server` or framework.
- **Headers** -- goflux context headers are prefixed with `X-Goflux-` in HTTP headers. On the subscriber side, `X-Goflux-*` headers are extracted and stripped of the prefix.
- **OTel context propagation** -- HTTP is synchronous, so the transport uses parent-child spans (not links) via `ExtractContext` / `InjectContext` with the standard `propagation.HeaderCarrier`.
- **Message ID** -- if `goflux.WithMessageID` is set on the publish context, the ID is sent via the `X-Message-ID` header. The subscriber exposes it as `msg.ID`; it is not put into the handler context.
- **Close** -- all `Close()` methods are no-ops. Lifecycle management belongs to the outer HTTP server.

## Pub/Sub Example

```go
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"

	json "github.com/foomo/goencode/json/v1"
	"github.com/foomo/goflux"
	gofluxhttp "github.com/foomo/goflux/transport/http"
)

type Event struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	codec := json.NewCodec[Event]()

	// Subscriber -- exposes an HTTP handler, does not own a listener.
	sub := gofluxhttp.NewSubscriber[Event](codec.Decode)

	// Build the handler and mount it at POST /hooks/events.created.
	handler := sub.Handler("events.created", func(ctx context.Context, msg goflux.Message[Event]) error {
		fmt.Printf("received: %s %s\n", msg.Payload.ID, msg.Payload.Name)
		return nil
	})

	mux := http.NewServeMux()
	mux.Handle("/hooks/events.created", handler)

	// Listen before publishing, so the first request cannot be refused.
	ln, err := net.Listen("tcp", ":8080")
	if err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{Handler: mux}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	// Publisher -- POSTs to the subscriber's endpoint.
	pub := gofluxhttp.NewPublisher[Event]("http://localhost:8080/hooks", codec.Encode, nil)

	if err := pub.Publish(ctx, "events.created", Event{ID: "1", Name: "signup"}); err != nil {
		log.Fatal(err)
	}
}
```

## Request-Reply Example

```go
package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"

	json "github.com/foomo/goencode/json/v1"
	gofluxhttp "github.com/foomo/goflux/transport/http"
)

type OrderRequest struct {
	ItemID string `json:"item_id"`
	Qty    int    `json:"qty"`
}

type OrderResponse struct {
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
}

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reqCodec := json.NewCodec[OrderRequest]()
	respCodec := json.NewCodec[OrderResponse]()

	// Responder -- handles incoming requests.
	responder := gofluxhttp.NewResponder[OrderRequest, OrderResponse](reqCodec, respCodec)
	ready := make(chan struct{})
	go func() {
		_ = responder.ServeWithReady(ctx, "orders.create", func(ctx context.Context, req OrderRequest) (OrderResponse, error) {
			return OrderResponse{OrderID: "ord-42", Status: "created"}, nil
		}, func() { close(ready) })
	}()
	<-ready

	// Mount the responder's mux on an HTTP server. Listen before requesting,
	// so the first request cannot be refused.
	ln, err := net.Listen("tcp", ":8081")
	if err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{Handler: responder.Mux()}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()

	// Requester -- sends a request and receives a response.
	requester := gofluxhttp.NewRequester[OrderRequest, OrderResponse](
		"http://localhost:8081", reqCodec, respCodec, nil,
	)

	resp, err := requester.Request(ctx, "orders.create", OrderRequest{ItemID: "sku-1", Qty: 3})
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("order: %s status: %s\n", resp.OrderID, resp.Status)
}
```
