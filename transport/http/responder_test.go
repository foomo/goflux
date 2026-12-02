package http_test

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/foomo/goencode/json/v1"
	"github.com/foomo/goflux/transport/http"
	"github.com/foomo/gofuncy"
)

// TestResponder_ServeWithReady asserts that a request sent right after ready
// fires reaches the registered route instead of a 404.
func TestResponder_ServeWithReady(t *testing.T) {
	t.Parallel()

	codec := json.NewCodec[Event]()
	responder := http.NewResponder(codec, codec)

	s := httptest.NewServer(responder.Mux())
	t.Cleanup(s.Close)

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	gofuncy.StartWithReady(ctx, func(ctx context.Context, ready gofuncy.ReadyFunc) error {
		return responder.ServeWithReady(ctx, "greet", func(_ context.Context, req Event) (Event, error) {
			return Event{ID: "re:" + req.ID}, nil
		}, ready)
	}, gofuncy.WithName("responder"))

	requester := http.NewRequester(s.URL, codec, codec, s.Client())

	resp, err := requester.Request(t.Context(), "greet", Event{ID: "1"})
	if err != nil {
		t.Fatal(err)
	}

	if resp.ID != "re:1" {
		t.Fatalf("expected re:1, got %q", resp.ID)
	}
}
