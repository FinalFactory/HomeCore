package bus

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

// Bus embeds a NATS JetStream server directly inside HomeCore Core.
type Bus struct {
	Server *natsserver.Server
	Conn   *nats.Conn
	JS     nats.JetStreamContext
}

func StartEmbedded(host string, port int, storeDir string) (*Bus, error) {
	if err := os.MkdirAll(storeDir, 0o750); err != nil {
		return nil, fmt.Errorf("create nats store dir: %w", err)
	}
	opts := &natsserver.Options{
		ServerName: "homecore-nats",
		Host:       host,
		Port:       port,
		JetStream:  true,
		StoreDir:   storeDir,
		DontListen: false,
	}
	srv, err := natsserver.NewServer(opts)
	if err != nil {
		return nil, fmt.Errorf("init embedded nats: %w", err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		return nil, fmt.Errorf("embedded nats failed to start within 10s")
	}

	nc, err := nats.Connect(srv.ClientURL(), nats.Name("homecore-core"))
	if err != nil {
		srv.Shutdown()
		return nil, fmt.Errorf("connect to embedded nats: %w", err)
	}
	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		srv.Shutdown()
		return nil, fmt.Errorf("init jetstream context: %w", err)
	}

	// Ensure durable HOMECORE stream exists.
	subjects := []string{"finance.>", "accounting.>", "assistant.>"}
	info, err := js.StreamInfo(sdk.StreamName)
	if errors.Is(err, nats.ErrStreamNotFound) {
		_, err = js.AddStream(&nats.StreamConfig{
			Name: sdk.StreamName,
			Subjects: append(subjects,
				"mail.>",
				"notify.>",
				"approvals.>",
				"module.>",
				"calendar.>",
				"cloud.>",
				"zeroaggro.>",
				"hausbuch.>",
			),
			Storage:   nats.FileStorage,
			Retention: nats.LimitsPolicy,
			MaxAge:    7 * 24 * time.Hour,
		})
	} else if err == nil {
		cfg := info.Config
		for _, subject := range subjects {
			if !slices.Contains(cfg.Subjects, subject) && !slices.Contains(cfg.Subjects, ">") {
				cfg.Subjects = append(cfg.Subjects, subject)
			}
		}
		if len(cfg.Subjects) != len(info.Config.Subjects) {
			_, err = js.UpdateStream(&cfg)
		}
	}
	if err != nil {
		nc.Close()
		srv.Shutdown()
		return nil, fmt.Errorf("configure jetstream stream: %w", err)
	}

	return &Bus{Server: srv, Conn: nc, JS: js}, nil
}

func (b *Bus) Close() {
	if b.Conn != nil {
		b.Conn.Drain()
		b.Conn.Close()
	}
	if b.Server != nil {
		b.Server.Shutdown()
	}
}
