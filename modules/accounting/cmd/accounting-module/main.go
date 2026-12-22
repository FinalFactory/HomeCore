package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/homecore/homecore/modules/accounting/internal/api"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/ingest"
	"github.com/homecore/homecore/modules/accounting/internal/vault"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

func env(name, fallback string) string {
	if x := os.Getenv(name); x != "" {
		return x
	}
	return fallback
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	p, e := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if e != nil {
		log.Fatal(e)
	}
	defer p.Close()
	if _, e = p.Exec(ctx, db.Migration); e != nil {
		log.Fatal(e)
	}
	nc, e := nats.Connect(env("NATS_URL", nats.DefaultURL), nats.Name("homecore-accounting"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if e != nil {
		log.Fatal(e)
	}
	defer nc.Close()
	js, e := nc.JetStream()
	if e != nil {
		log.Fatal(e)
	}
	s := api.Server{Service: ingest.Service{DB: p, Vault: vault.Vault(env("ACCOUNTING_VAULT_DIR", "/data/accounting-vault")), Core: env("CORE_URL", "http://core:8080"), Finance: env("FINANCE_URL", "http://finance:8085"), Mail: env("MAIL_URL", "http://mail:8081"), Secret: os.Getenv("HOMECORE_INTERNAL_SECRET"), JS: js}}
	go s.Subscribe(ctx)
	srv := http.Server{Addr: ":8086", Handler: s.Routes(sdk.NewCoreKeyProvider(s.Core, nil)), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute}
	go func() {
		if e := srv.ListenAndServe(); e != nil && e != http.ErrServerClosed {
			log.Fatal(e)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if e = srv.Shutdown(shutdown); e != nil {
		log.Print(e)
	}
}
