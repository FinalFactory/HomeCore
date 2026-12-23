package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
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
	"github.com/homecore/homecore/modules/llm-sorter/internal/ui"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/homecore/homecore/sdk/go/moduleui"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

// Bind the stored credential to the operator-approved destination. Changing
// OPENAI_BASE_URL must never forward an existing key to a new host.
type settings struct {
	llm.Config
	SealedKey []byte `json:"sealed_key,omitempty"`
}

func (s *service) keyBox() (cipher.AEAD, error) {
	block, err := aes.NewCipher(sdk.DeriveSubkey([]byte(s.secret), "sorter-api-key"))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

type service struct {
	baseCtx                          context.Context
	apiKey                           string
	sealedKey                        []byte
	recent                           [50]classification
	cursor                           int
	db                               *pgxpool.Pool
	js                               nats.JetStreamContext
	local, cloud, mail, core, secret string
	mu                               sync.RWMutex
	config                           llm.Config
	pullMu                           sync.Mutex
	pull                             pullState
	pullCancel                       context.CancelFunc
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
		baseCtx: ctx,
		db:      db,
		local:   env("OLLAMA_URL", "http://host.docker.internal:11434"),
		cloud:   env("OPENAI_BASE_URL", "https://api.openai.com"),
		mail:    env("MAIL_URL", env("HOMECORE_MAIL_URL", "http://mail:8081")),
		core:    env("CORE_URL", "http://core:8080"),
		secret:  os.Getenv("HOMECORE_INTERNAL_SECRET"),
	}
	if s.secret == "" {
		log.Fatal("HOMECORE_INTERNAL_SECRET is required")
	}
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS sorter_settings (singleton boolean PRIMARY KEY CHECK(singleton), config jsonb NOT NULL)`); err != nil {
		log.Fatal(err)
	}
	if err = s.loadSettings(ctx); err != nil {
		log.Fatal(err)
	}
	if err = s.loadHistory(ctx); err != nil {
		log.Fatal(err)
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

func (s *service) loadSettings(ctx context.Context) error {
	var saved settings
	err := s.db.QueryRow(ctx, "SELECT config FROM sorter_settings WHERE singleton").Scan(&saved)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	s.config = saved.Config
	if err != nil || s.validate(saved.Config) != nil {
		s.config = llm.Config{Provider: "ollama", Endpoint: s.local, Model: env("OLLAMA_MODEL", "qwen3.5:4b")}
		if err := s.validate(s.config); err != nil {
			return err
		}
	}
	if len(saved.SealedKey) == 0 {
		return nil
	}
	box, err := s.keyBox()
	if err != nil {
		return err
	}
	key, err := box.Open(nil, nil, saved.SealedKey, []byte(s.cloud))
	if err != nil || (saved.Provider == "openai" && saved.Endpoint != s.cloud) {
		log.Println("Removing saved key unavailable for this destination")
		_, err = s.db.Exec(ctx, "UPDATE sorter_settings SET config=config-'sealed_key' WHERE singleton AND config=$1", saved)
		return err
	}
	s.apiKey, s.sealedKey = string(key), saved.SealedKey
	return nil
}

func (s *service) validate(c llm.Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.Provider == "openai" && c.Endpoint != s.cloud {
		return errors.New("cloud endpoint must match OPENAI_BASE_URL")
	}
	return nil
}

func (s *service) client() llm.Client {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return llm.Client{Config: s.config, APIKey: env("LLM_API_KEY", s.apiKey)}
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
	moduleui.Mount(mux, ui.Assets)
	mux.HandleFunc("GET /widget", s.widget)
	mux.HandleFunc("GET /models", s.models)
	mux.HandleFunc("GET /models/pull", s.pullModelStatus)
	mux.HandleFunc("POST /models/pull", s.startPullModel)
	mux.HandleFunc("DELETE /models/pull", s.cancelPullModel)
	mux.HandleFunc("POST /test-connection", s.testConnection)
	mux.HandleFunc("GET /activity", s.activity)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		client := s.client()
		json.NewEncoder(w).Encode(map[string]any{"key_configured": client.APIKey != "", "key_managed": os.Getenv("LLM_API_KEY") != "", "provider": client.Config.Provider, "model": client.Config.Model, "consumer_ready": s.ready.Load(), "processed": s.processed.Load(), "retries": s.retries.Load(), "ollama_url": s.local, "openai_base_url": s.cloud})
	})
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		cfg := s.client().Config
		cfg.Categories = cfg.EffectiveCategories()
		json.NewEncoder(w).Encode(cfg)
	})
	mux.HandleFunc("PUT /config", func(w http.ResponseWriter, r *http.Request) {
		if !admin(w, r) {
			return
		}
		input, ok := s.readProvider(w, r)
		if !ok {
			return
		}
		c := input.Config
		if len(c.Categories) > 0 {
			norm, err := llm.NormalizeCategories(c.Categories)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			c.Categories = norm
		} else {
			// Preserve existing custom categories if omitted by an older client.
			s.mu.RLock()
			c.Categories = append([]llm.Category(nil), s.config.Categories...)
			s.mu.RUnlock()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		key, sealed := s.apiKey, s.sealedKey
		if input.APIKey != nil {
			key = *input.APIKey
			sealed = nil
			if key != "" {
				box, err := s.keyBox()
				if err != nil {
					http.Error(w, "key storage unavailable", 503)
					return
				}
				sealed = box.Seal(nil, nil, []byte(key), []byte(s.cloud))
			}
		}
		if _, err := s.db.Exec(r.Context(), `INSERT INTO sorter_settings VALUES(true,$1) ON CONFLICT(singleton) DO UPDATE SET config=excluded.config`, settings{Config: c, SealedKey: sealed}); err != nil {
			http.Error(w, "settings unavailable", 503)
			return
		}
		s.config = c
		s.apiKey, s.sealedKey = key, sealed
		w.Header().Set("Content-Type", "application/json")
		respCfg := c
		respCfg.Categories = respCfg.EffectiveCategories()
		json.NewEncoder(w).Encode(respCfg)
	})
	mux.HandleFunc("POST /classify", func(w http.ResponseWriter, r *http.Request) {
		if claims := sdk.ClaimsFromContext(r.Context()); claims == nil || !claims.IsAdmin() {
			http.Error(w, "admin required", 403)
			return
		}
		var input llm.Mail
		if !decode(w, r, &input) {
			return
		}
		if strings.TrimSpace(input.Subject+input.Body+input.HTML) == "" {
			http.Error(w, "mail required", 400)
			return
		}
		start := time.Now()
		result, err := s.client().Classify(r.Context(), input)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			llm.Result
			Latency int64 `json:"latency_ms"`
		}{result, time.Since(start).Milliseconds()})
	})
	return sdk.RequireModuleEd25519(keys, "core.llm-sorter", mux)
}
