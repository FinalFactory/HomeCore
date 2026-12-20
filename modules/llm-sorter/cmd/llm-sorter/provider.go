package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/homecore/homecore/modules/llm-sorter/internal/llm"
	sdk "github.com/homecore/homecore/sdk/go"
)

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
