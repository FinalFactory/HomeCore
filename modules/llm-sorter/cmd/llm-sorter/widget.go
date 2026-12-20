package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
)

type classification struct {
	at      time.Time
	flagged bool
}

func (s *service) recordClassification(flagged bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recent[s.cursor] = classification{time.Now(), flagged}
	s.cursor = (s.cursor + 1) % len(s.recent)
}

func (s *service) widget(w http.ResponseWriter, r *http.Request) {
	widget := sdk.ModuleWidget{ModuleID: "core.llm-sorter", Title: "Mail Sorter", Icon: "llm-sorter", Status: "ok", UpdatedAt: time.Now().UTC()}
	cfg := s.client().Config
	provider := "Ollama"
	if cfg.Provider == "openai" {
		provider = "OpenAI"
	}
	widget.Metrics = []sdk.WidgetMetric{{Label: "Provider", Value: provider}, {Label: "Model", Value: cfg.Model}}
	widget.StatusText = "Listening"
	if !s.ready.Load() {
		widget.Status = "idle"
		widget.StatusText = "Waiting for mail stream"
	}
	s.mu.RLock()
	recent := s.recent
	s.mu.RUnlock()
	flagged, count := 0, 0
	for _, item := range recent {
		if time.Since(item.at) < 24*time.Hour {
			count++
			if item.flagged {
				flagged++
			}
		}
	}
	widget.Summary = fmt.Sprintf("%d classified in the last day (latest 100 since startup)", count)
	if flagged > 0 {
		widget.Status = "warning"
		widget.Alerts = []sdk.WidgetAlert{{Level: "warning", Message: fmt.Sprintf("Possible prompt injection in %d messages", flagged)}}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(widget)
}
