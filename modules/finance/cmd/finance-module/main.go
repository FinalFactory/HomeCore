package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/finalfactory/finalcloud/modules/finance/internal/api"
	"github.com/finalfactory/finalcloud/modules/finance/internal/crypto"
	"github.com/finalfactory/finalcloud/modules/finance/internal/db"
	"github.com/finalfactory/finalcloud/modules/finance/internal/fints"
	"github.com/finalfactory/finalcloud/modules/finance/internal/paypal"
	"github.com/finalfactory/finalcloud/modules/finance/internal/tagger"
	sdk "github.com/finalfactory/finalcloud/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

func env(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	master, err := sdk.LoadMasterKey()
	if err != nil {
		log.Fatal(err)
	}
	box, err := crypto.NewBox(sdk.DeriveSubkey(master, "finance-credentials"))
	if err != nil {
		log.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal("database configuration invalid")
	}
	defer pool.Close()
	if _, err = pool.Exec(ctx, db.SQL); err != nil {
		log.Fatal("database initialization failed")
	}
	nc, err := nats.Connect(env("NATS_URL", nats.DefaultURL), nats.Name("finalcloud-finance"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if err != nil {
		log.Fatal("NATS configuration invalid")
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		log.Fatal("JetStream initialization failed")
	}
	client := &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	bank := &fints.Service{Pool: pool, Box: box, Runner: fints.Worker{}, PayPal: paypal.Client{Base: paypal.Live, HTTP: client}}
	h, err := strconv.Atoi(env("FINANCE_SYNC_INTERVAL_HOURS", "6"))
	if err != nil || h < 1 {
		log.Fatal("invalid sync interval")
	}
	coreURL := env("CORE_URL", "http://core:8080")
	aiToken := env("FINALCLOUD_AI_TOKEN", os.Getenv("FINALCLOUD_INTERNAL_SECRET"))
	local := &tagger.Tagger{
		Pool:    pool,
		Box:     box,
		Gateway: sdk.NewAIClient(coreURL, aiToken),
		Client:  client,
		Model:   env("OLLAMA_MODEL", "qwen3.5:4b"),
	}
	if enabled, _ := strconv.ParseBool(env("FINANCE_OLLAMA_ENABLED", "true")); enabled {
		if rawURL := os.Getenv("OLLAMA_URL"); rawURL != "" {
			if !local.Gateway.Configured() || rawURL != "http://host.docker.internal:11434" {
				local.URL = rawURL
			}
		}
	}
	go bank.Schedule(ctx, h)
	go db.Publish(ctx, pool, js)
	go local.Consume(ctx, js)
	srv := api.Server{Service: bank, Tagger: local}
	httpSrv := http.Server{Addr: env("FINANCE_MODULE_ADDR", ":8085"), Handler: srv.Routes(sdk.NewCoreKeyProvider(coreURL, nil)), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := httpSrv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdown)
}
