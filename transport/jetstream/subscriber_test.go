package jetstream_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/foomo/goencode/json/v1"
	"github.com/foomo/goflux"
	fluxjetstream "github.com/foomo/goflux/transport/jetstream"
	"github.com/foomo/gofuncy"
	"github.com/nats-io/nats.go/jetstream"
)

// Compile-time interface compliance check.
var _ goflux.Subscriber[Event] = (*fluxjetstream.Subscriber[Event])(nil)

func ExampleNewSubscriber() {
	srv, conn := newServer()
	defer srv.Shutdown()
	defer conn.Close()

	js, err := fluxjetstream.NewStream(context.Background(), conn,
		jetstream.StreamConfig{
			Name:     "EVENTS",
			Subjects: []string{"events.>"},
		})
	if err != nil {
		panic(err)
	}

	cons, err := js.CreateConsumer(context.Background(), "EVENTS", jetstream.ConsumerConfig{
		Durable:   "processor",
		AckPolicy: jetstream.AckExplicitPolicy,
	})
	if err != nil {
		panic(err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	var once sync.Once

	sub := fluxjetstream.NewSubscriber(cons, json.NewCodec[Event]().Decode)

	gofuncy.Start(ctx, func(ctx context.Context) error {
		return sub.Subscribe(ctx, "events.created", func(_ context.Context, msg goflux.Message[Event]) error {
			once.Do(func() {
				fmt.Println(msg.Subject, msg.Payload)
				cancel()
			})

			return nil
		})
	})

	// Publish a raw message via JetStream.
	if _, err := js.Publish(context.Background(), "events.created", []byte(`{"id":"1","name":"foo"}`)); err != nil {
		panic(err)
	}

	<-ctx.Done()

	// Output: events.created {1 foo}
}

// Compile-time check: the subscriber supports readiness signalling.
var _ goflux.ReadySubscriber[Event] = (*fluxjetstream.Subscriber[Event])(nil)

// TestSubscriber_handlerPublishesDoNotInheritMessageID asserts that messages
// published from a handler do not inherit the received message ID, so the
// stream does not drop them as duplicates when they land in the same stream.
func TestSubscriber_handlerPublishesDoNotInheritMessageID(t *testing.T) {
	t.Parallel()

	type received struct{ msgID, ctxID string }

	got := make(chan received, 1)

	var pub atomic.Pointer[fluxjetstream.Publisher[Event]]

	handler := func(ctx context.Context, msg goflux.Message[Event]) error {
		if msg.Subject != "consume.run" {
			return msg.Ack()
		}

		got <- received{msgID: msg.ID, ctxID: goflux.MessageID(ctx)}

		for i := range 3 {
			if err := pub.Load().Publish(ctx, "consume.out", Event{ID: fmt.Sprint(i)}); err != nil {
				return err
			}
		}

		return msg.Ack()
	}

	_, js, _ := startSubscriber(t, t.Context(), handler)
	pub.Store(fluxjetstream.NewPublisher(js, json.NewCodec[Event]().Encode))

	if err := pub.Load().Publish(goflux.WithMessageID(t.Context(), "id-1"), "consume.run", Event{ID: "in"}); err != nil {
		t.Fatal(err)
	}

	if r := <-got; r.msgID != "id-1" || r.ctxID != "" {
		t.Fatalf("expected msg.ID id-1 and no ctx ID, got %+v", r)
	}

	stream, err := js.Stream(t.Context(), "CONSUME")
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)

	for {
		info, err := stream.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		if info.State.Msgs == 4 {
			return
		}

		if time.Now().After(deadline) {
			t.Fatalf("expected 4 stored messages, got %d", info.State.Msgs)
		}

		time.Sleep(50 * time.Millisecond)
	}
}

func TestPullExpiry(t *testing.T) {
	t.Parallel()

	errHandler := jetstream.ConsumeErrHandler(func(jetstream.ConsumeContext, error) {})

	for name, tc := range map[string]struct {
		opts []jetstream.PullConsumeOpt
		want time.Duration
	}{
		"goflux default": {
			opts: []jetstream.PullConsumeOpt{jetstream.PullExpiry(fluxjetstream.DefaultPullExpiry), errHandler},
			want: fluxjetstream.DefaultPullExpiry,
		},
		"caller overrides default": {
			opts: []jetstream.PullConsumeOpt{jetstream.PullExpiry(fluxjetstream.DefaultPullExpiry), errHandler, jetstream.PullExpiry(time.Minute)},
			want: time.Minute,
		},
		"fallback without expiry": {
			opts: []jetstream.PullConsumeOpt{errHandler},
			want: jetstream.DefaultExpires,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := fluxjetstream.PullExpiry(tc.opts); got != tc.want {
				t.Fatalf("expected %s, got %s", tc.want, got)
			}
		})
	}
}
