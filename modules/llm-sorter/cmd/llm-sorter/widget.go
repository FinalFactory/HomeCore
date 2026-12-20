package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
)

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
	recent := s.history()
	flagged, count := 0, 0
	for _, item := range recent {
		if time.Since(item.CreatedAt) < 24*time.Hour {
			count++
			if item.Suspicious {
				flagged++
			}
		}
	}
	widget.Summary = fmt.Sprintf("%d classified in the last day (latest %d)", count, len(s.recent))
	if flagged > 0 {
		widget.Status = "warning"
		widget.Alerts = []sdk.WidgetAlert{{Level: "warning", Message: fmt.Sprintf("Possible prompt injection in %d messages", flagged)}}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(widget)
}
