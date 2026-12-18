package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/homecore/homecore/modules/mail/internal/api"
	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/homecore/homecore/modules/mail/internal/db"
	"github.com/homecore/homecore/modules/mail/internal/imapworker"
	"github.com/nats-io/nats.go"
)

func main() {
	listenAddr := envOr("MAIL_MODULE_ADDR", ":8081")
	dbURL := envOr("DATABASE_URL", "postgres://homecore:homecore@localhost:5432/homecore?sslmode=disable")
	natsURL := envOr("NATS_URL", "nats://localhost:4222")
	blobDir := envOr("MAIL_BLOB_DIR", "./data/mail-blobs")

	var key []byte
	if raw := os.Getenv("HOMECORE_MASTER_KEY"); raw != "" {
		var err error
		key, err = hex.DecodeString(raw)
		if err != nil || len(key) != 32 {
			log.Fatal("HOMECORE_MASTER_KEY must be a 64-char hex string")
		}
	} else {
		log.Println("WARN: HOMECORE_MASTER_KEY not set; using ephemeral dev key")
		key = make([]byte, 32)
		_, _ = rand.Read(key)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	box, err := crypto.NewBox(key)
	if err != nil {
		log.Fatalf("init crypto box: %v", err)
	}

	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	var js nats.JetStreamContext
	if nc, err := nats.Connect(natsURL, nats.Name("homecore-mod-mail"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1)); err == nil {
		defer nc.Close()
		js, _ = nc.JetStream()
		log.Printf("Connected to NATS at %s", natsURL)
	} else {
		log.Printf("WARN: NATS not reachable at %s (%v); continuing without event publishing", natsURL, err)
	}

	workers := imapworker.NewManager(pool, box, js, blobDir)
	if err := workers.Reconcile(ctx); err != nil {
		log.Printf("WARN: initial worker reconcile: %v", err)
	}
	defer workers.StopAll()

	srv := api.NewServer(pool, box, workers, js)
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("HomeCore Mail Module listening on %s", listenAddr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("Shutting down HomeCore Mail Module...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
}

func envOr(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
