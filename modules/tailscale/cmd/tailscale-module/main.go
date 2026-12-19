package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/homecore/homecore/modules/tailscale/internal/tsbridge"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	target := os.Getenv("HOMECORE_CORE_URL")
	if target == "" {
		target = "http://core:8080"
	}
	bridge, err := tsbridge.New(target, os.Getenv("TS_STATE_DIR"))
	if err != nil {
		log.Fatal(err)
	}
	defer bridge.Disconnect()
	if key := os.Getenv("TAILSCALE_AUTH_KEY"); key != "" {
		if err := bridge.Configure(key); err != nil {
			log.Fatal(err)
		}
	}
	srv := &http.Server{Addr: ":8084", Handler: bridge.Routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
