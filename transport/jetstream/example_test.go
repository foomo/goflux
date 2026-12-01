package jetstream_test

import (
	"fmt"
	"os"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

type Event struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func newServer() (*natsserver.Server, *nats.Conn) {
	// Without StoreDir every server shares nats-server's default
	// os.TempDir()/nats/jetstream, so parallel tests and reruns see each
	// other's streams and consumer state.
	storeDir, err := os.MkdirTemp("", "goflux-jetstream-")
	if err != nil {
		panic(fmt.Sprintf("store dir: %s", err))
	}

	opts := &natsserver.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		NoLog:     true,
		JetStream: true,
		StoreDir:  storeDir,
	}

	srv, err := natsserver.NewServer(opts)
	if err != nil {
		panic(fmt.Sprintf("nats server: %s", err))
	}

	srv.Start()

	if !srv.ReadyForConnections(5e9) { // 5s
		panic("nats server not ready")
	}

	conn, err := nats.Connect(srv.ClientURL(), nats.Timeout(10*time.Second))
	if err != nil {
		srv.Shutdown()
		panic(fmt.Sprintf("nats connect: %s", err))
	}

	return srv, conn
}
