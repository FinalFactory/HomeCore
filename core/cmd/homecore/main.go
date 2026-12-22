package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/homecore/homecore/core/internal/bus"
	"github.com/homecore/homecore/core/internal/config"
	"github.com/homecore/homecore/core/internal/db"
	"github.com/homecore/homecore/core/internal/modules"
	"github.com/homecore/homecore/core/internal/server"
	"github.com/homecore/homecore/core/internal/vault"
)

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "auth" {
		os.Exit(runAuthCLI(os.Args[2:]))
	}
	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	v, err := vault.New(cfg.VaultKey)
	if err != nil {
		log.Fatalf("init vault: %v", err)
	}

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	eventBus, err := bus.StartEmbedded(cfg.NATSHost, cfg.NATSPort, cfg.NATSDataDir)
	if err != nil {
		log.Fatalf("start embedded nats: %v", err)
	}
	defer eventBus.Close()
	log.Printf("Embedded NATS JetStream listening at %s", eventBus.Server.ClientURL())

	modMgr := modules.NewManager(pool, cfg.TokenPrivateKey, cfg.DockerSock)
	modMgr.SetRuntimeOptions(modules.RuntimeOptions{
		DatabaseURL:        cfg.DatabaseURL,
		MasterKeyHex:       cfg.MasterKeyHex,
		InternalSecret:     cfg.InternalSecret,
		DockerNetwork:      cfg.DockerNetwork,
		DataHostDir:        cfg.DataHostDir,
		ModuleRegistry:     cfg.ModuleRegistry,
		ModuleTag:          cfg.ModuleTag,
		CoreInternalURL:    cfg.CoreInternalURL,
		NATSInternalURL:    cfg.NATSInternalURL,
		DefaultOllamaURL:   cfg.DefaultOllamaURL,
		DefaultOllamaModel: cfg.DefaultOllamaModel,
		TailscaleAuthKey:   cfg.TailscaleAuthKey,
	})
	if err := modMgr.DiscoverLocalManifests(ctx, cfg.ModulesDir, map[string]string{
		"core.finance": cfg.FinanceURL, "core.accounting": cfg.AccountingURL,
		"core.mail": cfg.MailURL, "core.calendar": cfg.CalendarURL,
		"core.llm-sorter": cfg.LLMURL, "core.tailscale": cfg.TailscaleURL,
	}); err != nil {
		log.Printf("WARN: module discovery: %v", err)
	}

	srv := server.New(cfg, pool, v, eventBus, modMgr)
	if err := srv.Start(ctx); err != nil {
		log.Fatalf("initialize core: %v", err)
	}
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("HomeCore Core listening on %s", cfg.ListenAddr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("Shutting down HomeCore Core...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutCtx)
}
