package main

import (
	"context"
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
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/nats-io/nats.go"
)

func main() {
	listenAddr := envOr("MAIL_MODULE_ADDR", ":8081")
	dbURL := envOr("DATABASE_URL", "postgres://homecore:homecore@localhost:5432/homecore?sslmode=disable")
	natsURL := envOr("NATS_URL", "nats://localhost:4222")
	blobDir := envOr("MAIL_BLOB_DIR", "./data/mail-blobs")

	master, err := sdk.LoadMasterKey()
	if err != nil {
		log.Fatal(err)
	}
	key := sdk.DeriveSubkey(master, "mail-credentials")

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

	legacy, err := crypto.NewBox(master)
	if err != nil {
		log.Fatal(err)
	}
	if err = db.MigrateCredentials(ctx, pool, legacy, box); err != nil {
		log.Fatalf("credential migration: %v", err)
	}
	nc, err := nats.Connect(natsURL, nats.Name("homecore-mod-mail"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		log.Fatal(err)
	}

	workers := imapworker.NewManager(ctx, pool, box, js, blobDir)
	if err := workers.Reconcile(ctx); err != nil {
		log.Printf("WARN: initial worker reconcile: %v", err)
	}
	defer workers.StopAll()

	srv := api.NewServer(pool, box, workers, blobDir)
	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           srv.Routes(sdk.NewCoreKeyProvider(envOr("CORE_URL", "http://core:8080"), nil)),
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
