package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/homecore/homecore/modules/llm-sorter/internal/llm"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

type service struct {
	db                               *pgxpool.Pool
	js                               nats.JetStreamContext
	local, cloud, mail, core, secret string
	mu                               sync.RWMutex
	config                           llm.Config
	ready                            atomic.Bool
	processed, retries               atomic.Uint64
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	s := &service{
		db:     db,
		local:  env("OLLAMA_URL", "http://host.docker.internal:11434"),
		cloud:  env("OPENAI_BASE_URL", "https://api.openai.com"),
		mail:   env("MAIL_URL", env("HOMECORE_MAIL_URL", "http://mail:8081")),
		core:   env("CORE_URL", "http://core:8080"),
		secret: os.Getenv("HOMECORE_INTERNAL_SECRET"),
	}
	if s.secret == "" {
		log.Fatal("HOMECORE_INTERNAL_SECRET is required")
	}
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS sorter_settings (singleton boolean PRIMARY KEY CHECK(singleton), config jsonb NOT NULL)`); err != nil {
		log.Fatal(err)
	}
	err = db.QueryRow(ctx, "SELECT config FROM sorter_settings WHERE singleton").Scan(&s.config)
	if errors.Is(err, pgx.ErrNoRows) {
		s.config = llm.Config{Provider: "ollama", Endpoint: s.local, Model: env("OLLAMA_MODEL", "qwen2.5:7b")}
	} else if err != nil {
		log.Fatal(err)
	}
	if err = s.validate(s.config); err != nil {
		// Changing an operator-approved destination must never transfer prior consent.
		log.Println("Resetting invalid provider settings to local defaults")
		s.config = llm.Config{Provider: "ollama", Endpoint: s.local, Model: env("OLLAMA_MODEL", "qwen2.5:7b")}
		if err = s.validate(s.config); err != nil {
			log.Fatal(err)
		}
	}
	nc, err := nats.Connect(env("NATS_URL", nats.DefaultURL), nats.Name("homecore-sorter"), nats.RetryOnFailedConnect(true), nats.MaxReconnects(-1))
	if err != nil {
		log.Fatal(err)
	}
	defer nc.Close()
	s.js, err = nc.JetStream()
	if err != nil {
		log.Fatal(err)
	}
	go s.consume(ctx)
	srv := &http.Server{Addr: ":8083", Handler: s.routes(sdk.NewCoreKeyProvider(s.core, nil)), ReadHeaderTimeout: 10 * time.Second}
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

func (s *service) validate(c llm.Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if (c.Provider == "ollama" && c.Endpoint != s.local) || (c.Provider == "openai" && c.Endpoint != s.cloud) {
		return errors.New("endpoint must match OLLAMA_URL or OPENAI_BASE_URL for this provider")
	}
	return nil
}

func (s *service) client() llm.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return llm.Client{Config: s.config, APIKey: os.Getenv("LLM_API_KEY")}
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	if sdk.DecodeJSON(w, r, 2<<20, target) != nil {
		http.Error(w, "invalid JSON", 400)
		return false
	}
	return true
}

func (s *service) routes(keys *sdk.PublicKeyProvider) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"provider": s.client().Config.Provider, "consumer_ready": s.ready.Load(), "processed": s.processed.Load(), "retries": s.retries.Load(), "ollama_url": s.local, "openai_base_url": s.cloud})
	})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s.client().Config)
	})
	mux.HandleFunc("PUT /config", func(w http.ResponseWriter, r *http.Request) {
		if claims := sdk.ClaimsFromContext(r.Context()); claims == nil || !claims.IsAdmin() {
			http.Error(w, "admin required", 403)
			return
		}
		var c llm.Config
		if !decode(w, r, &c) {
			return
		}
		if c.Endpoint == "" {
			c.Endpoint = s.local
			if c.Provider == "openai" {
				c.Endpoint = s.cloud
			}
		}
		if err := s.validate(c); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, err := s.db.Exec(r.Context(), `INSERT INTO sorter_settings VALUES(true,$1) ON CONFLICT(singleton) DO UPDATE SET config=excluded.config`, c); err != nil {
			http.Error(w, "settings unavailable", 503)
			return
		}
		s.config = c
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(c)
	})
	mux.HandleFunc("POST /classify", func(w http.ResponseWriter, r *http.Request) {
		var input llm.Mail
		if !decode(w, r, &input) {
			return
		}
		if strings.TrimSpace(input.Subject+input.Body+input.HTML) == "" {
			http.Error(w, "mail required", 400)
			return
		}
		result, err := s.client().Classify(r.Context(), input)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
	return sdk.RequireModuleEd25519(keys, "core.llm-sorter", mux)
}
