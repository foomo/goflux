package jetstream_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/foomo/goencode/json/v1"
	"github.com/foomo/goflux"
	gsemconv "github.com/foomo/goflux/semconv"
	fluxjetstream "github.com/foomo/goflux/transport/jetstream"
	"github.com/nats-io/nats.go/jetstream"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Compile-time interface compliance check.
var _ goflux.Publisher[Event] = (*fluxjetstream.Publisher[Event])(nil)

func ExampleNewPublisher() {
	srv, conn := newServer()
	defer srv.Shutdown()
	defer conn.Close()

	js, err := fluxjetstream.NewStream(context.Background(), conn, jetstream.StreamConfig{
		Name:     "EVENTS",
		Subjects: []string{"events.>"},
	})
	if err != nil {
		panic(err)
	}

	// Create a pull consumer to observe the published message.
	cons, err := js.CreateConsumer(context.Background(), "EVENTS", jetstream.ConsumerConfig{
		Durable:   "observer",
		AckPolicy: jetstream.AckExplicitPolicy,
	})
	if err != nil {
		panic(err)
	}

	pub := fluxjetstream.NewPublisher(js, json.NewCodec[Event]().Encode)
	if err := pub.Publish(context.Background(), "events.created", Event{ID: "1", Name: "foo"}); err != nil {
		panic(err)
	}

	msgs, err := cons.Fetch(1)
	if err != nil {
		panic(err)
	}

	for msg := range msgs.Messages() {
		fmt.Println(string(msg.Data()))
		_ = msg.Ack()
	}

	// Output: {"id":"1","name":"foo"}
}

// TestPublisher_messageIDDeduplicates asserts that the goflux message ID is
// sent as Nats-Msg-Id, so the stream stores a repeated publish only once, the
// repeated publish still succeeds, and its span carries
// goflux.message.duplicate.
func TestPublisher_messageIDDeduplicates(t *testing.T) {
	t.Parallel()

	srv := startServerOnPort(t, -1)
	conn, _, _ := connectWithReconnect(t, srv.ClientURL())

	js, err := fluxjetstream.NewStream(t.Context(), conn, jetstream.StreamConfig{Name: "DEDUP", Subjects: []string{"dedup.>"}})
	if err != nil {
		t.Fatal(err)
	}

	spans := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))

	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })

	tel, err := goflux.NewTelemetry(goflux.WithTracerProvider(tp))
	if err != nil {
		t.Fatal(err)
	}

	pub := fluxjetstream.NewPublisher(js, json.NewCodec[Event]().Encode, fluxjetstream.WithTelemetry(tel))
	ctx := goflux.WithMessageID(t.Context(), "id-1")

	for range 2 {
		if err := pub.Publish(ctx, "dedup.run", Event{ID: "1"}); err != nil {
			t.Fatal(err)
		}
	}

	if err := pub.Publish(goflux.WithMessageID(t.Context(), "id-2"), "dedup.run", Event{ID: "2"}); err != nil {
		t.Fatal(err)
	}

	stream, err := js.Stream(t.Context(), "DEDUP")
	if err != nil {
		t.Fatal(err)
	}

	info, err := stream.Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if info.State.Msgs != 2 {
		t.Fatalf("expected 2 stored messages, got %d", info.State.Msgs)
	}

	var duplicates []int

	for i, span := range spans.GetSpans() {
		for _, attr := range span.Attributes {
			if attr.Key == gsemconv.MessageDuplicateKey && attr.Value.AsBool() {
				duplicates = append(duplicates, i)
			}
		}
	}

	if len(duplicates) != 1 || duplicates[0] != 1 {
		t.Fatalf("expected only the second publish span to be marked duplicate, got spans %v", duplicates)
	}
}
