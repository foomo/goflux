package nats_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/foomo/goencode/json/v1"
	"github.com/foomo/goflux"
	fluxnats "github.com/foomo/goflux/transport/nats"
	"github.com/nats-io/nats.go"
)

// Compile-time interface compliance checks.
var (
	_ goflux.Publisher[Event]        = (*fluxnats.Publisher[Event])(nil)
	_ goflux.Subscriber[Event]       = (*fluxnats.Subscriber[Event])(nil)
	_ goflux.Requester[Event, Event] = (*fluxnats.Requester[Event, Event])(nil)
	_ goflux.Responder[Event, Event] = (*fluxnats.Responder[Event, Event])(nil)
)

func ExampleNewPublisher() {
	srv, conn := newServer()
	defer srv.Shutdown()
	defer conn.Close()

	// Subscribe via raw NATS to observe the published message.
	ch := make(chan []byte, 1)

	sub, err := conn.Subscribe("events", func(msg *nats.Msg) {
		ch <- msg.Data
	})
	if err != nil {
		panic(err)
	}

	defer func() { _ = sub.Unsubscribe() }()

	pub := fluxnats.NewPublisher(conn, json.NewCodec[Event]().Encode)
	if err := pub.Publish(context.Background(), "events", Event{ID: "1", Name: "foo"}); err != nil {
		panic(err)
	}

	fmt.Println(string(<-ch))

	// Output: {"id":"1","name":"foo"}
}

// TestPublisher_messageIDHeader asserts that the goflux message ID is sent as
// the native Nats-Msg-Id header and nothing else.
func TestPublisher_messageIDHeader(t *testing.T) {
	t.Parallel()

	srv, conn := newServer()
	t.Cleanup(srv.Shutdown)
	t.Cleanup(conn.Close)

	sub, err := conn.SubscribeSync("events")
	if err != nil {
		t.Fatal(err)
	}

	if err := conn.Flush(); err != nil {
		t.Fatal(err)
	}

	pub := fluxnats.NewPublisher(conn, json.NewCodec[Event]().Encode)
	if err := pub.Publish(goflux.WithMessageID(t.Context(), "id-1"), "events", Event{ID: "1"}); err != nil {
		t.Fatal(err)
	}

	msg, err := sub.NextMsgWithContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if got := msg.Header.Get(nats.MsgIdHdr); got != "id-1" {
		t.Fatalf("expected Nats-Msg-Id id-1, got %q", got)
	}

	if got := msg.Header.Get(goflux.MessageIDHeader); got != "" {
		t.Fatalf("expected no %s header, got %q", goflux.MessageIDHeader, got)
	}
}

// TestPublisher_transportError asserts that a failed send is wrapped with
// ErrPublish and ErrTransport, so RetryPublisher predicates can match it.
func TestPublisher_transportError(t *testing.T) {
	t.Parallel()

	srv, conn := newServer()
	defer srv.Shutdown()

	conn.Close()

	pub := fluxnats.NewPublisher(conn, json.NewCodec[Event]().Encode)

	err := pub.Publish(t.Context(), "events", Event{ID: "1"})
	if !errors.Is(err, goflux.ErrPublish) || !errors.Is(err, goflux.ErrTransport) || !errors.Is(err, nats.ErrConnectionClosed) {
		t.Fatalf("expected ErrPublish, ErrTransport and ErrConnectionClosed, got %v", err)
	}
}
