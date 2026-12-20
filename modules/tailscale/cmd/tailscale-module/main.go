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
	sdk "github.com/homecore/homecore/sdk/go"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	target := os.Getenv("CORE_URL")
	if target == "" {
		target = os.Getenv("HOMECORE_CORE_URL")
	}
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
	srv := &http.Server{Addr: ":8084", Handler: bridge.Routes(sdk.NewCoreKeyProvider(target, nil)), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		log.Printf("HTTP shutdown: %v", err)
	}
}
