package middleware_test

import (
	"context"
	"fmt"

	"github.com/foomo/goflux"
	"github.com/foomo/goflux/middleware"
)

// ExampleInjectHeader demonstrates injecting the full message header into
// the context so downstream code can access it via HeaderFromContext.
func ExampleInjectHeader() {
	header := goflux.Header{}
	header.Set("X-Tenant", "acme")
	header.Set("X-Region", "eu-west-1")

	msg := goflux.NewMessageWithHeader("events", "payload", header)

	handler := middleware.InjectHeader[string]()(
		func(ctx context.Context, msg goflux.Message[string]) error {
			h := goflux.HeaderFromContext(ctx)
			fmt.Println("tenant:", h.Get("X-Tenant"))
			fmt.Println("region:", h.Get("X-Region"))

			return nil
		},
	)

	_ = handler(context.Background(), msg)
	// Output:
	// tenant: acme
	// region: eu-west-1
}
