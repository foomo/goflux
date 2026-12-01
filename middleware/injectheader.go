package middleware

import (
	"context"

	"github.com/foomo/goflux"
)

// InjectHeader returns a [goflux.Middleware] that injects the message's [goflux.Header] into
// the context via [goflux.WithHeader]. Downstream code can read it with
// [goflux.HeaderFromContext].
//
// No transport does this automatically, so use this middleware when
// downstream code reads [goflux.HeaderFromContext].
func InjectHeader[T any]() goflux.Middleware[T] {
	return func(next goflux.Handler[T]) goflux.Handler[T] {
		return func(ctx context.Context, msg goflux.Message[T]) error {
			if msg.Header != nil {
				ctx = goflux.WithHeader(ctx, msg.Header)
			}

			return next(ctx, msg)
		}
	}
}
