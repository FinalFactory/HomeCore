package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/homecore/homecore/modules/llm-sorter/internal/llm"
	sdk "github.com/homecore/homecore/sdk/go"
)

type pullState struct {
	Active    bool      `json:"active"`
	Model     string    `json:"model,omitempty"`
	Endpoint  string    `json:"endpoint,omitempty"`
	Status    string    `json:"status,omitempty"`
	Completed int64     `json:"completed,omitempty"`
	Total     int64     `json:"total,omitempty"`
	Percent   int       `json:"percent,omitempty"`
	Done      bool      `json:"done,omitempty"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
}

type providerInput struct {
	llm.Config
	APIKey *string `json:"api_key"`
}

func admin(w http.ResponseWriter, r *http.Request) bool {
	if claims := sdk.ClaimsFromContext(r.Context()); claims == nil || !claims.IsAdmin() {
		http.Error(w, "admin required", 403)
		return false
	}
	return true
}

func (s *service) readProvider(w http.ResponseWriter, r *http.Request) (providerInput, bool) {
	var input providerInput
	if !decode(w, r, &input) {
		return input, false
	}
	if input.Endpoint == "" {
		input.Endpoint = s.local
		if input.Provider == "openai" {
			input.Endpoint = s.cloud
		}
	}
	if err := s.validate(input.Config); err != nil {
		http.Error(w, err.Error(), 400)
		return input, false
	}
	if input.APIKey != nil {
		key := strings.TrimSpace(*input.APIKey)
		if os.Getenv("LLM_API_KEY") != "" || input.Provider != "openai" || strings.ContainsAny(key, "\r\n") || len(key) > 8192 || s.secret == "" {
			http.Error(w, "invalid or operator-managed API key", 400)
			return input, false
		}
		input.APIKey = &key
	}
	return input, true
}

func (s *service) models(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	endpoint := r.URL.Query().Get("endpoint")
	if endpoint == "" {
		endpoint = s.local
		if c := s.client().Config; c.Provider == "ollama" {
			endpoint = c.Endpoint
		}
	}
	client := llm.Client{Config: llm.Config{Provider: "ollama", Endpoint: endpoint, Model: "discovery"}}
	if err := client.Config.Validate(); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	models, err := client.Models(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"models": models})
}

func (s *service) testConnection(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	client := s.client()
	if r.ContentLength != 0 {
		input, ok := s.readProvider(w, r)
		if !ok {
			return
		}
		client.Config = input.Config
		if input.APIKey != nil {
			client.APIKey = *input.APIKey
		}
	}
	start := time.Now()
	models, err := client.Models(r.Context())
	reply := map[string]any{"ok": err == nil, "message": "Provider connected", "latency_ms": time.Since(start).Milliseconds()}
	if err != nil {
		reply["message"] = err.Error()
	} else if client.Config.Provider == "ollama" {
		installed := false
		for _, m := range models {
			if strings.TrimSuffix(m.Name, ":latest") == strings.TrimSuffix(client.Config.Model, ":latest") {
				installed = true
				break
			}
		}
		reply["model_installed"] = installed
		reply["ok"] = installed
		reply["message"] = "Connected · model installed"
		if !installed {
			reply["message"] = "Ollama connected, but the model is not installed"
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(reply)
}

func (s *service) pullModelStatus(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	s.pullMu.Lock()
	st := s.pull
	s.pullMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}

func (s *service) startPullModel(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
		Model    string `json:"model"`
	}
	if r.ContentLength != 0 && !decode(w, r, &req) {
		return
	}
	cur := s.client().Config
	endpoint := strings.TrimSpace(req.Endpoint)
	if endpoint == "" {
		endpoint = s.local
		if cur.Provider == "ollama" && cur.Endpoint != "" {
			endpoint = cur.Endpoint
		}
	}
	model := strings.TrimSpace(req.Model)
	if model == "" && cur.Provider == "ollama" {
		model = cur.Model
	}
	client := llm.Client{Config: llm.Config{Provider: "ollama", Endpoint: endpoint, Model: model}}
	if err := client.Config.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.pullMu.Lock()
	if s.pull.Active {
		st := s.pull
		s.pullMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(st)
		return
	}
	parent := s.baseCtx
	if parent == nil {
		parent = context.Background()
	}
	pullCtx, cancel := context.WithCancel(parent)
	s.pullCancel = cancel
	s.pull = pullState{
		Active:    true,
		Model:     model,
		Endpoint:  endpoint,
		Status:    "Starting download…",
		UpdatedAt: time.Now().UTC(),
	}
	initial := s.pull
	s.pullMu.Unlock()

	go func() {
		defer cancel()
		err := client.PullModel(pullCtx, func(p llm.PullProgress) {
			s.pullMu.Lock()
			defer s.pullMu.Unlock()
			if !s.pull.Active {
				return
			}
			if p.Status != "" {
				s.pull.Status = p.Status
			}
			if p.Total > 0 {
				s.pull.Total = p.Total
				s.pull.Completed = p.Completed
				pct := int((p.Completed * 100) / p.Total)
				if pct < 0 {
					pct = 0
				} else if pct > 100 {
					pct = 100
				}
				s.pull.Percent = pct
			}
			s.pull.UpdatedAt = time.Now().UTC()
		})
		s.pullMu.Lock()
		defer s.pullMu.Unlock()
		s.pull.Active = false
		s.pullCancel = nil
		s.pull.UpdatedAt = time.Now().UTC()
		switch {
		case err == nil:
			s.pull.Done = true
			s.pull.Percent = 100
			s.pull.Status = "Model installed"
			s.pull.Error = ""
		case errors.Is(err, context.Canceled):
			s.pull.Done = false
			s.pull.Status = "Download canceled"
			s.pull.Error = ""
		default:
			s.pull.Done = false
			s.pull.Status = "Download failed"
			s.pull.Error = err.Error()
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(initial)
}

func (s *service) cancelPullModel(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	s.pullMu.Lock()
	cancel := s.pullCancel
	if cancel != nil {
		s.pull.Active = false
		s.pull.Status = "Download canceled"
		s.pull.UpdatedAt = time.Now().UTC()
		s.pullCancel = nil
	}
	st := s.pull
	s.pullMu.Unlock()
	if cancel != nil {
		cancel()
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(st)
}
