package main

import (
	"testing"

	"github.com/homecore/homecore/sdk/go/moduletest"
)

func TestUIAndWidget(t *testing.T) {
	s := service{}
	s.config.Provider = "ollama"
	s.config.Model = "test"
	s.recordClassification(true)
	widget := moduletest.CheckUI(t, "core.llm-sorter", s.routes)
	if len(widget.Alerts) != 1 || widget.Status != "warning" || len(widget.Metrics) < 2 || widget.Metrics[1].Value != "test" {
		t.Fatal(widget)
	}
}
