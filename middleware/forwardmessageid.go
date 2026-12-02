package middleware

import (
	"context"

	"github.com/foomo/goflux"
)

// ForwardMessageID returns a [goflux.Middleware] that puts the received
// [goflux.Message.ID] into the context via [goflux.WithMessageID], so messages
// published from the handler carry the same ID. Use this with pipe's
// [pipe.WithMiddleware] (or [pipe.WithMapMiddleware] for NewMap and
// NewFlatMap) to forward message IDs across pipe stages.
//
// Transports never forward the ID on their own. The ID is the Nats-Msg-Id on
// NATS, so forward it only into a different JetStream stream: a forwarded
// message that lands in the same stream as the received one is dropped as a
// duplicate within the stream's Duplicates window. [pipe.NewFlatMap] derives
// one ID per item from the forwarded ID.
//
// [pipe.WithMiddleware]: https://pkg.go.dev/github.com/foomo/goflux/pipe#WithMiddleware
// [pipe.WithMapMiddleware]: https://pkg.go.dev/github.com/foomo/goflux/pipe#WithMapMiddleware
// [pipe.NewFlatMap]: https://pkg.go.dev/github.com/foomo/goflux/pipe#NewFlatMap
func ForwardMessageID[T any]() goflux.Middleware[T] {
	return func(next goflux.Handler[T]) goflux.Handler[T] {
		return func(ctx context.Context, msg goflux.Message[T]) error {
			if id := msg.ID; id != "" {
				ctx = goflux.WithMessageID(ctx, id)
			}

			return next(ctx, msg)
		}
	}
}
